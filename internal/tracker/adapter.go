package tracker

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// Adapter talks to one tracker. docs/76-issue-tracker-adapters.md owns the contract.
//
// An adapter implements the operations and nothing around them: Client adds the timeout, the
// retry, the redaction of errors and the check of every returned item. Return an *Error to name
// the kind of a failure.
type Adapter interface {
	Check(ctx context.Context, request Request) (CheckResult, error)
	// Find returns the items of request.Fingerprint in every state, from all pages.
	Find(ctx context.Context, request Request) ([]RemoteItem, error)
	Create(ctx context.Context, request Request) (RemoteItem, error)
	Comment(ctx context.Context, request Request) (RemoteItem, error)
	Reopen(ctx context.Context, request Request) (RemoteItem, error)
	Status(ctx context.Context, request Request) (RemoteItem, error)
}

// State is the state of a tracker item. An adapter that cannot map a tracker's own state passes
// it on unchanged, which Client rejects.
type State string

const (
	StateOpen   State = "open"
	StateClosed State = "closed"
)

// RemoteItem is an item as the tracker reports it.
type RemoteItem struct {
	ID          string
	URL         string
	State       State
	Fingerprint string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	// Existing marks a create that returned an item made earlier.
	Existing bool
	// Note says why Client emptied a field.
	Note string
}

// Consistency says whether find sees an item right after create.
type Consistency string

const (
	ConsistencyImmediate Consistency = "immediate"
	ConsistencyLagged    Consistency = "lagged"

	// FindStatesAll is the only accepted CheckResult.FindStates: find returns closed items too.
	FindStatesAll = "all"
)

// CheckResult is what an adapter declares about itself and its account.
type CheckResult struct {
	Principal       string
	FindStates      string
	FindConsistency Consistency
	// HasStatus says that Status works. A lagged adapter needs it to confirm a create.
	HasStatus bool
	Warnings  []string
}

// ErrorKind classifies a tracker failure.
type ErrorKind string

const (
	KindAuth        ErrorKind = "auth"
	KindNotFound    ErrorKind = "not_found"
	KindRateLimited ErrorKind = "rate_limited"
	KindUnavailable ErrorKind = "unavailable"
	KindProtocol    ErrorKind = "protocol"
	KindInvalid     ErrorKind = "invalid"
)

var errorKinds = []ErrorKind{KindAuth, KindNotFound, KindRateLimited, KindUnavailable, KindProtocol, KindInvalid}

// Error is a typed tracker failure. Text that did not come from DVA's own source code goes into
// Response or Stderr, which are withheld when the secret list is incomplete. Message is not.
type Error struct {
	Kind     ErrorKind
	Message  string
	Response string
	Stderr   string
	// StderrCut says that Stderr lost its beginning. Keep at least 64 KiB, or it is withheld.
	StderrCut bool
	// Item is the item the failure is about. It is set when create returned an item that does not
	// carry the fingerprint or its label, so that the report can name that item.
	Item *RemoteItem

	// mismatch marks a single-item answer about an item of another fingerprint.
	mismatch bool
	// notStarted marks an operation that the end of the run prevented, so it wrote nothing.
	notStarted bool
}

func (e *Error) Error() string {
	text := string(e.Kind) + ": " + e.Message
	if e.Response != "" {
		text += ": " + e.Response
	}
	return text
}

// Missing says that the tracker has no item of this problem under the id it was asked for.
func (e *Error) Missing() bool { return e.Kind == KindNotFound || e.mismatch }

// maybeWritten says that a failed write leaves open whether the tracker carried it out.
func (e *Error) maybeWritten() bool { return e.Kind.unclear() && !e.notStarted }

// Errorf returns an Error whose message holds only DVA's own words.
func Errorf(kind ErrorKind, format string, args ...any) *Error {
	return &Error{Kind: kind, Message: fmt.Sprintf(format, args...)}
}

func (k ErrorKind) known() bool { return slices.Contains(errorKinds, k) }

// transient failures are worth one more attempt of a read.
func (k ErrorKind) transient() bool { return k == KindUnavailable || k == KindRateLimited }

// unclear failures of a write leave open whether the tracker carried it out.
func (k ErrorKind) unclear() bool { return k == KindUnavailable || k == KindProtocol }
