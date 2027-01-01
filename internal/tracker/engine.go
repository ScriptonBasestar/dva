package tracker

import (
	"bytes"
	"context"
	"errors"
	"math/big"
	"slices"
	"strings"
	"time"
)

// RunLimit bounds the sending of one run: the check and every item together.
const RunLimit = 60 * time.Second

const maxListedIDs = 10

// Outcome is what happened to one item.
type Outcome string

const (
	OutcomeCreated   Outcome = "created"
	OutcomeCommented Outcome = "commented"
	OutcomeReopened  Outcome = "reopened"
	OutcomeUnchanged Outcome = "unchanged"
	OutcomeError     Outcome = "error"
)

// Policy is the dedupe block of the config.
type Policy struct {
	Silent bool // on_open: silent
	Reopen bool // on_closed: reopen
}

// Result is the outcome of one item. With OutcomeError, Err is set, and ID and URL name the
// item when one is known.
type Result struct {
	Outcome  Outcome
	ID       string
	URL      string
	Err      *Error
	Warnings []string
}

// Send checks the adapter once and reports every item, within RunLimit. It returns one result
// per item, in order. When the check fails nothing is sent and each result holds its error.
func Send(ctx context.Context, client *Client, policy Policy, projectKey string, items []Item) ([]Result, CheckResult) {
	if len(items) == 0 {
		return nil, CheckResult{}
	}
	ctx, cancel := context.WithTimeout(ctx, RunLimit)
	defer cancel()
	results := make([]Result, len(items))
	check, err := client.Check(ctx, projectKey)
	if err != nil {
		for i := range results {
			results[i] = Result{Outcome: OutcomeError, Err: asError(err)}
		}
		return results, CheckResult{}
	}
	engine := NewEngine(client, check, policy)
	for i, item := range items {
		if ctx.Err() != nil {
			results[i] = Result{Outcome: OutcomeError, Err: runEnded(ctx)}
			continue
		}
		results[i] = engine.Report(ctx, item)
	}
	return results, check
}

func asError(err error) *Error {
	if typed, ok := errors.AsType[*Error](err); ok {
		return typed
	}
	return Errorf(KindUnavailable, "the operation failed")
}

// Engine applies the dedupe table of docs/76-issue-tracker-config.md. It never closes an item.
type Engine struct {
	client *Client
	check  CheckResult
	policy Policy
}

// NewEngine takes the result of Client.Check, which says how a create is confirmed.
func NewEngine(client *Client, check CheckResult, policy Policy) *Engine {
	return &Engine{client: client, check: check, policy: policy}
}

// Report finds the item of a problem and creates, comments on or reopens it.
func (e *Engine) Report(ctx context.Context, item Item) Result {
	r := &report{Engine: e, item: item}
	r.run(ctx)
	return r.result
}

type report struct {
	*Engine
	item   Item
	result Result
}

func (r *report) warn(text string) {
	if text != "" && !slices.Contains(r.result.Warnings, text) {
		r.result.Warnings = append(r.result.Warnings, text)
	}
}

func (r *report) about(item RemoteItem) {
	r.result.ID, r.result.URL = item.ID, item.URL
	r.warn(item.Note)
}

func (r *report) fail(err error) {
	r.result.Outcome, r.result.Err = OutcomeError, asError(err)
	if item := r.result.Err.Item; item != nil {
		r.about(*item)
	}
}

func (r *report) run(ctx context.Context) {
	items, err := r.client.Find(ctx, r.item, "")
	if err != nil {
		r.fail(err)
		return
	}
	open, closed := split(items)
	switch {
	case len(open) > 0:
		r.onOpen(ctx, open)
	case len(closed) > 0:
		r.onClosed(ctx, closed)
	default:
		r.create(ctx, nil)
	}
}

func (r *report) onOpen(ctx context.Context, open []RemoteItem) {
	target := r.oldest(open)
	r.about(target)
	if r.policy.Silent {
		r.result.Outcome = OutcomeUnchanged
		return
	}
	if r.comment(ctx, target.ID) {
		r.result.Outcome = OutcomeCommented
	}
}

func (r *report) onClosed(ctx context.Context, closed []RemoteItem) {
	if r.policy.Reopen {
		r.reopen(ctx, newest(closed))
		return
	}
	r.create(ctx, closed)
}

func (r *report) reopen(ctx context.Context, target RemoteItem) {
	r.about(target)
	if _, err := r.client.reopen(ctx, r.item, target.ID); err != nil {
		r.fail(err)
		if r.result.Err.Kind.unclear() {
			r.warn("the item may have been reopened")
		}
		return
	}
	if r.comment(ctx, target.ID) {
		r.result.Outcome = OutcomeReopened
		return
	}
	r.warn("the item was reopened without a comment")
}

// comment cannot verify an unclear failure: find does not return comments.
func (r *report) comment(ctx context.Context, id string) bool {
	if _, err := r.client.comment(ctx, r.item, id); err != nil {
		r.fail(err)
		if r.result.Err.Kind.unclear() {
			r.warn("the comment may have been added")
		}
		return false
	}
	return true
}

// create makes a new item. closed are the earlier items of the same problem.
func (r *report) create(ctx context.Context, closed []RemoteItem) {
	created, err := r.attempt(ctx, closed)
	if err == nil && created.Existing && created.State == StateClosed {
		if slices.ContainsFunc(closed, func(c RemoteItem) bool { return c.ID == created.ID }) {
			// The key already covers this item, so another attempt would get the same answer.
			r.about(created)
			r.fail(Errorf(KindProtocol, "create returned a closed item that find had listed"))
			return
		}
		r.warn("find omitted closed item " + created.ID)
		closed = append(slices.Clone(closed), created)
		if r.policy.Reopen {
			r.reopen(ctx, newest(closed))
			return
		}
		created, err = r.attempt(ctx, closed)
		if err == nil && created.Existing {
			r.about(created)
			r.fail(Errorf(KindProtocol, "create returned an existing item twice"))
			return
		}
	}
	switch {
	case err != nil:
		r.recheck(ctx, err)
	case created.Existing:
		r.onOpen(ctx, []RemoteItem{created})
	default:
		r.confirm(ctx, created)
	}
}

func (r *report) attempt(ctx context.Context, closed []RemoteItem) (RemoteItem, error) {
	draft := r.item
	ids := make([]string, 0, len(closed))
	for _, item := range closed {
		ids = append(ids, item.ID)
	}
	if len(closed) > 0 {
		previous := newest(closed)
		r.warn(previous.Note)
		draft = draft.WithPrevious(previous.URL)
	}
	request := draft.Request(OperationCreate, "")
	key := draft.IdempotencyKey(ids...)
	request.IdempotencyKey = &key
	return r.client.create(ctx, request)
}

// recheck looks for the item of a create that failed without a clear answer.
func (r *report) recheck(ctx context.Context, cause error) {
	r.fail(cause)
	if !r.result.Err.Kind.unclear() {
		return
	}
	items, err := r.client.Find(ctx, r.item, "")
	open, _ := split(items)
	if err != nil || len(open) == 0 {
		r.warn("the item may have been created")
		return
	}
	r.warn("create failed (" + r.result.Err.Error() + "), but an open item was found afterwards")
	r.about(r.oldest(open))
	r.result.Outcome, r.result.Err = OutcomeCreated, nil
}

// confirm makes sure that the next run finds the new item. One it does not find would be
// created again on every failure.
func (r *report) confirm(ctx context.Context, created RemoteItem) {
	r.about(created)
	r.result.Outcome = OutcomeCreated
	if created.State == StateClosed {
		r.warn("the new item is closed")
	}
	var missing bool
	var err error
	if r.check.FindConsistency == ConsistencyLagged {
		_, err = r.client.Status(ctx, r.item, created.ID)
		if err != nil {
			missing = asError(err).Missing()
		}
	} else {
		var items []RemoteItem
		items, err = r.client.Find(ctx, r.item, created.ID)
		if err == nil {
			missing = !slices.ContainsFunc(items, func(i RemoteItem) bool { return i.ID == created.ID })
			if open, _ := split(items); !missing && len(open) > 1 {
				r.oldest(open)
			}
		}
	}
	switch {
	case missing:
		r.fail(Errorf(KindInvalid, "fingerprint label not applied: the new item is not found by its fingerprint"))
	case err != nil:
		r.warn("the new item is not confirmed (" + asError(err).Error() + ")")
	}
}

func split(items []RemoteItem) (open, closed []RemoteItem) {
	for _, item := range items {
		if item.State == StateOpen {
			open = append(open, item)
		} else {
			closed = append(closed, item)
		}
	}
	return open, closed
}

// oldest picks the item every machine agrees on and warns about the others.
func (r *report) oldest(open []RemoteItem) RemoteItem {
	open = slices.SortedFunc(slices.Values(open), func(a, b RemoteItem) int {
		switch {
		case a.CreatedAt.Equal(b.CreatedAt):
			return compareIDs(a.ID, b.ID)
		case a.CreatedAt.IsZero():
			return 1
		case b.CreatedAt.IsZero():
			return -1
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	var others []string
	for _, item := range open[1:] {
		if len(others) == maxListedIDs {
			others = append(others, "…")
			break
		}
		others = append(others, item.ID)
	}
	if len(others) > 0 {
		r.warn("several open items have this fingerprint; the oldest is " + open[0].ID + ", the others are " + strings.Join(others, ", "))
	}
	return open[0]
}

// newest picks the closed item to reopen or to link to. An item without a date never wins over
// a dated one.
func newest(closed []RemoteItem) RemoteItem {
	return slices.MaxFunc(closed, func(a, b RemoteItem) int {
		if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
			return order
		}
		return compareIDs(a.ID, b.ID)
	})
}

// Current is the item the next report of a problem would act on: the oldest open one, or else
// the newest closed one. The warnings name other open items. items must not be empty.
func Current(items []RemoteItem) (RemoteItem, []string) {
	open, closed := split(items)
	if len(open) == 0 {
		return newest(closed), nil
	}
	r := &report{}
	item := r.oldest(open)
	return item, r.result.Warnings
}

// compareIDs orders two decimal ids by value and any other pair by bytes.
func compareIDs(a, b string) int {
	if decimal(a) && decimal(b) {
		x, _ := new(big.Int).SetString(a, 10)
		y, _ := new(big.Int).SetString(b, 10)
		if order := x.Cmp(y); order != 0 {
			return order
		}
	}
	return bytes.Compare([]byte(a), []byte(b))
}

func decimal(id string) bool {
	return id != "" && !strings.ContainsFunc(id, func(r rune) bool { return r < '0' || r > '9' })
}
