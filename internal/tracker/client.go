package tracker

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// DefaultTimeout bounds one attempt of one operation.
const DefaultTimeout = 15 * time.Second

const maxIDBytes = 200

// Client calls an adapter and makes its answers safe to use: what it returns is redacted,
// bounded and format-checked.
type Client struct {
	adapter    Adapter
	redactor   *Redactor
	timeout    time.Duration
	retryPause time.Duration
}

// NewClient wraps adapter. A timeout of 0 means DefaultTimeout.
func NewClient(adapter Adapter, redactor *Redactor, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Client{adapter: adapter, redactor: redactor, timeout: timeout, retryPause: time.Second}
}

// Check asks the adapter who it is and refuses one that breaks the contract. It writes nothing.
func (c *Client) Check(ctx context.Context, projectKey string) (CheckResult, error) {
	// A check is about no problem, but a request always carries a fingerprint.
	fingerprint := Fingerprint(projectKey, "check", "-", "-", "")
	probe := Item{ProjectKey: projectKey, Fingerprint: fingerprint, Label: Label(fingerprint)}
	result, err := call(ctx, c, true, func(ctx context.Context) (CheckResult, error) {
		return c.adapter.Check(ctx, probe.Request(OperationCheck, ""))
	})
	if err != nil {
		return CheckResult{}, err
	}
	switch {
	case result.FindStates != FindStatesAll:
		return CheckResult{}, Errorf(KindProtocol, "check must declare find_states: all")
	case result.FindConsistency != ConsistencyImmediate && result.FindConsistency != ConsistencyLagged:
		return CheckResult{}, Errorf(KindProtocol, "check must declare find_consistency: immediate or lagged")
	case result.FindConsistency == ConsistencyLagged && !result.HasStatus:
		return CheckResult{}, Errorf(KindProtocol, "find_consistency: lagged needs a status operation")
	}
	result.Principal = c.redactor.MessageExcerpt(result.Principal).Text
	warnings := make([]string, 0, len(result.Warnings))
	for _, warning := range result.Warnings {
		warnings = append(warnings, c.redactor.MessageExcerpt(warning).Text)
	}
	result.Warnings = warnings
	return result, nil
}

// Find returns the items of item's fingerprint. createdID names an item that a create just
// returned, for a tracker that can be told to include it.
func (c *Client) Find(ctx context.Context, item Item, createdID string) ([]RemoteItem, error) {
	request := item.Request(OperationFind, "")
	request.CreatedID = createdID
	return call(ctx, c, true, func(ctx context.Context) ([]RemoteItem, error) {
		items, err := c.adapter.Find(ctx, request)
		if err != nil {
			return nil, err
		}
		return c.accept(items, item.Fingerprint)
	})
}

// Status reads one item again.
func (c *Client) Status(ctx context.Context, item Item, id string) (RemoteItem, error) {
	return c.one(ctx, true, c.adapter.Status, item.Request(OperationStatus, id))
}

func (c *Client) create(ctx context.Context, request Request) (RemoteItem, error) {
	return c.one(ctx, false, c.adapter.Create, request)
}

func (c *Client) comment(ctx context.Context, item Item, id string) (RemoteItem, error) {
	return c.one(ctx, false, c.adapter.Comment, item.Request(OperationComment, id))
}

func (c *Client) reopen(ctx context.Context, item Item, id string) (RemoteItem, error) {
	reopened, err := c.one(ctx, false, c.adapter.Reopen, item.Request(OperationReopen, id))
	if err == nil && reopened.State != StateOpen {
		err = Errorf(KindProtocol, "the item is still closed after reopen")
	}
	return reopened, err
}

func (c *Client) one(ctx context.Context, retry bool, operation func(context.Context, Request) (RemoteItem, error), request Request) (RemoteItem, error) {
	return call(ctx, c, retry, func(ctx context.Context) (RemoteItem, error) {
		answer, err := operation(ctx, request)
		if err != nil {
			return RemoteItem{}, err
		}
		items, err := c.accept([]RemoteItem{answer}, request.Fingerprint)
		if err != nil {
			return RemoteItem{}, err
		}
		if len(items) == 0 {
			failure := &Error{Kind: KindProtocol, Message: "the returned item has another fingerprint", mismatch: true}
			if request.Operation == OperationCreate {
				failure.Item = &answer
			}
			return RemoteItem{}, failure
		}
		if request.ID != nil && items[0].ID != *request.ID {
			return RemoteItem{}, Errorf(KindProtocol, "the returned item has another id")
		}
		return items[0], nil
	})
}

// call runs one operation under its timeout. Only reads retry, once: a repeated write could
// repeat its effect.
func call[T any](ctx context.Context, c *Client, retry bool, operation func(context.Context) (T, error)) (T, error) {
	if ctx.Err() != nil {
		var none T
		failure := runEnded(ctx)
		failure.notStarted = true
		return none, failure
	}
	for {
		attempt, cancel := context.WithTimeout(ctx, c.timeout)
		result, err := operation(attempt)
		timedOut := attempt.Err() != nil
		cancel()
		if err == nil {
			return result, nil
		}
		failure := c.failure(ctx, err, timedOut)
		var none T
		if !retry || !failure.Kind.transient() || ctx.Err() != nil {
			return none, failure
		}
		retry = false
		select {
		case <-ctx.Done():
			return none, failure
		case <-time.After(c.retryPause):
		}
	}
}

// failure types err and redacts all of its text.
func (c *Client) failure(ctx context.Context, err error, timedOut bool) *Error {
	typed, ok := errors.AsType[*Error](err)
	switch {
	case ok:
	case ctx.Err() != nil:
		return runEnded(ctx)
	case timedOut:
		return Errorf(KindUnavailable, "no answer within %s", c.timeout)
	default:
		typed = &Error{Kind: KindUnavailable, Message: "the tracker could not be reached", Response: err.Error()}
	}
	failure := &Error{
		Kind: typed.Kind, Message: typed.Message, mismatch: typed.mismatch,
		Response: c.redactor.MessageExcerpt(typed.Response).Text,
		Stderr:   c.redactor.StderrExcerpt(typed.Stderr, typed.StderrCut).Text,
	}
	if typed.Item != nil && c.cleared(typed.Item.ID) {
		item := c.withSafeURL(RemoteItem{ID: typed.Item.ID, URL: typed.Item.URL})
		failure.Item = &item
	}
	if !failure.Kind.known() {
		failure.Kind = KindProtocol
	}
	if !c.redactor.check.passes(failure.Message) {
		failure.Message = Withheld
	}
	return failure
}

// runEnded is the failure of work that the end of the whole run stopped or prevented.
func runEnded(ctx context.Context) *Error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return Errorf(KindUnavailable, "the run was cancelled")
	}
	return Errorf(KindUnavailable, "the time limit of the run was reached")
}

// accept keeps the items of one fingerprint and refuses the answer when one of them is
// malformed. An id is later passed to a command and a URL is sent out again, so both are
// untrusted input here.
func (c *Client) accept(items []RemoteItem, fingerprint string) ([]RemoteItem, error) {
	var accepted []RemoteItem
	for _, item := range items {
		if item.Fingerprint != fingerprint {
			continue
		}
		if !c.cleared(item.ID) {
			return nil, Errorf(KindProtocol, "an item has an unusable id")
		}
		if item.State != StateOpen && item.State != StateClosed {
			return nil, Errorf(KindProtocol, "an item has a state other than open or closed")
		}
		item = c.withSafeURL(item)
		// Pages can overlap when the list changes between two requests.
		if i := slices.IndexFunc(accepted, func(a RemoteItem) bool { return a.ID == item.ID }); i >= 0 {
			if accepted[i].State != item.State {
				return nil, Errorf(KindProtocol, "one item is returned as both open and closed")
			}
			continue
		}
		accepted = append(accepted, item)
	}
	return accepted, nil
}

func (c *Client) cleared(id string) bool { return validID(id) && c.redactor.check.passes(id) }

func (c *Client) withSafeURL(item RemoteItem) RemoteItem {
	item.Note = ""
	if item.URL != "" {
		if reason := c.rejectURL(item.URL); reason != "" {
			item.URL, item.Note = "", "the URL of item "+item.ID+" is left out: "+reason
		}
	}
	return item
}

// validID accepts one printable word that no program reads as an option.
func validID(id string) bool {
	return id != "" && len(id) <= maxIDBytes && utf8.ValidString(id) && !strings.HasPrefix(id, "-") &&
		!strings.ContainsFunc(id, func(r rune) bool { return unicode.IsSpace(r) || unprintable(r) })
}

func (c *Client) rejectURL(link string) string {
	switch {
	case webURL(link) == nil:
		return "it is not a plain http or https URL"
	case c.redactor.withhold:
		return "the list of secrets is incomplete"
	case !c.redactor.check.passes(link) || len(patternSpans(link)) > 0:
		return "it can hold a secret"
	}
	return ""
}
