// Package deadline reads the caller-owned absolute deadline DVA_DEADLINE and
// applies it to the contexts and commands DVA supervises.
//
// A caller (for example an agent hook enforcing a per-task time budget) sets
// DVA_DEADLINE to an absolute RFC 3339 time. DVA keeps owning timeouts,
// process-group termination and cleanup: every command it starts runs under
// min(its own effective budget, DVA_DEADLINE). The external deadline can only
// shorten a budget, never lengthen one.
package deadline

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Env names the external absolute deadline.
const Env = "DVA_DEADLINE"

// Source is the budget source label used in dry-run output and receipts.
const Source = "DVA_DEADLINE"

// lookupEnv is a test seam for the process environment.
var lookupEnv = os.LookupEnv

// Deadline is a validated external deadline. Value is the caller's original
// text; At is the parsed instant.
type Deadline struct {
	At    time.Time
	Value string
}

// InvalidError reports a DVA_DEADLINE value that is set but not RFC 3339.
type InvalidError struct {
	Value string
	Err   error
}

func (e *InvalidError) Error() string {
	if strings.TrimSpace(e.Value) == "" {
		return Env + " is set but empty: set an absolute RFC 3339 time such as 2026-11-28T09:30:00Z, or unset it"
	}
	return fmt.Sprintf("%s=%q is not an absolute RFC 3339 time such as 2026-11-28T09:30:00Z: %v", Env, e.Value, e.Err)
}

func (e *InvalidError) Unwrap() error { return e.Err }

// ExpiredError refuses to start a command because the external deadline has
// already passed. It matches context.DeadlineExceeded.
type ExpiredError struct {
	Value string
}

func (e *ExpiredError) Error() string {
	return fmt.Sprintf("external %s %s has already passed: refusing to start (external budget exhausted, not verified)", Env, e.Value)
}

func (e *ExpiredError) Unwrap() error { return context.DeadlineExceeded }

// ExceededError is the cancellation cause when DVA_DEADLINE, rather than a
// DVA-declared timeout, was the binding limit. It matches
// context.DeadlineExceeded so existing timed_out classification still applies.
type ExceededError struct {
	Value string
}

func (e *ExceededError) Error() string {
	return fmt.Sprintf("external %s %s reached: it was the binding limit (external budget exhausted, not verified)", Env, e.Value)
}

func (e *ExceededError) Unwrap() error { return context.DeadlineExceeded }

// Parse accepts RFC 3339 with or without fractional seconds and with `Z` or a
// numeric offset.
func Parse(value string) (time.Time, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || trimmed != value {
		return time.Time{}, &InvalidError{Value: value, Err: errors.New("value must be a non-empty timestamp without surrounding space")}
	}
	// time.RFC3339 accepts an optional fractional second when parsing.
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, &InvalidError{Value: value, Err: err}
	}
	return at.UTC(), nil
}

// FromEnvironment returns the external deadline, nil when DVA_DEADLINE is
// unset, or an *InvalidError when it is set but unparseable. A set value is
// never silently ignored.
func FromEnvironment() (*Deadline, error) {
	value, present := lookupEnv(Env)
	if !present {
		return nil, nil
	}
	at, err := Parse(value)
	if err != nil {
		return nil, err
	}
	return &Deadline{At: at, Value: value}, nil
}

// Start reads DVA_DEADLINE and refuses when it is invalid or already expired
// at now. It is the check every command-starting path makes first.
func Start(now time.Time) (*Deadline, error) {
	d, err := FromEnvironment()
	if err != nil || d == nil {
		return nil, err
	}
	if err := d.Check(now); err != nil {
		return nil, err
	}
	return d, nil
}

// Check returns an *ExpiredError when now is not before the deadline.
func (d *Deadline) Check(now time.Time) error {
	if d == nil || now.Before(d.At) {
		return nil
	}
	return &ExpiredError{Value: d.Value}
}

// Canonical is the deadline as canonical UTC RFC3339Nano, the same form the
// child composition grant carries.
func (d *Deadline) Canonical() string {
	return d.At.UTC().Format(time.RFC3339Nano)
}

// Remaining is the time left at now, never negative.
func (d *Deadline) Remaining(now time.Time) time.Duration {
	return max(time.Duration(0), d.At.Sub(now))
}

type contextKey struct{}

// Bound returns ctx limited by the external deadline. When ctx already ends at
// or before the external deadline, that earlier limit stays binding and the
// returned context only records d. Otherwise the returned context ends with an
// *ExceededError cause. A nil d returns a cancelable copy of ctx.
func (d *Deadline) Bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if d == nil {
		return context.WithCancel(ctx)
	}
	ctx = context.WithValue(ctx, contextKey{}, d)
	if current, ok := ctx.Deadline(); ok && !current.After(d.At) {
		return context.WithCancel(ctx)
	}
	return context.WithDeadlineCause(ctx, d.At, &ExceededError{Value: d.Value})
}

// FromContext returns the external deadline Bound recorded on ctx.
func FromContext(ctx context.Context) *Deadline {
	d, _ := ctx.Value(contextKey{}).(*Deadline)
	return d
}

// Binding reports whether ctx (or err) ended because DVA_DEADLINE was the
// binding limit.
func Binding(ctx context.Context, err error) bool {
	if _, ok := errors.AsType[*ExceededError](err); ok {
		return true
	}
	if ctx == nil {
		return false
	}
	_, ok := errors.AsType[*ExceededError](context.Cause(ctx))
	return ok
}

// Min selects the earlier of a DVA-owned limit and the external deadline. own
// is ignored when ownSet is false (an unbounded path). external reports
// whether DVA_DEADLINE is the selected (binding) limit; a tie keeps the
// DVA-owned limit binding, so the external deadline never claims a limit it
// did not shorten.
func Min(own time.Time, ownSet bool, d *Deadline) (limit time.Time, bounded, external bool) {
	switch {
	case d == nil:
		return own, ownSet, false
	case !ownSet || d.At.Before(own):
		return d.At, true, true
	default:
		return own, true, false
	}
}

// Environ returns env with DVA_DEADLINE set to d's original value, so a nested
// DVA process inherits exactly the caller's deadline. A nil d leaves env as is.
func Environ(env []string, d *Deadline) []string {
	if d == nil {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, Env+"=") {
			out = append(out, entry)
		}
	}
	return append(out, Env+"="+d.Value)
}
