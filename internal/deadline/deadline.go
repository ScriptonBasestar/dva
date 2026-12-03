// Package deadline reads the caller-owned absolute deadline DVA_DEADLINE and
// applies it to the contexts and commands DVA supervises.
//
// A caller (for example an agent hook enforcing a per-task time budget) sets
// DVA_DEADLINE to an absolute RFC 3339 time. DVA keeps owning timeouts,
// process-group termination and cleanup: every command it starts runs under
// min(its own effective budget, DVA_DEADLINE). The external deadline can only
// shorten a budget, never lengthen one.
//
// A caller that cannot fix an absolute time in advance (a hook that runs
// before a permission prompt whose wait must not count) sets the relative
// DVA_TIME_BUDGET_SECONDS instead. The outermost DVA converts it once, at its
// own start, into now+N, takes the earlier of that and any DVA_DEADLINE,
// exports the result as DVA_DEADLINE and removes DVA_TIME_BUDGET_SECONDS from
// its environment, so nested DVA processes inherit one absolute deadline and
// never restart the clock.
package deadline

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Env names the external absolute deadline.
const Env = "DVA_DEADLINE"

// BudgetEnv names the external relative budget in whole seconds.
const BudgetEnv = "DVA_TIME_BUDGET_SECONDS"

// Source is the budget source label of an absolute DVA_DEADLINE in dry-run
// output and receipts.
const Source = "DVA_DEADLINE"

// BudgetSource is the source label of a deadline this process derived from
// DVA_TIME_BUDGET_SECONDS.
const BudgetSource = "DVA_TIME_BUDGET_SECONDS"

// ProfileSource identifies the declared end-to-end budget of a CI profile.
const ProfileSource = "ci.end_to_end_timeout"

// maxBudgetSeconds keeps now+N inside time.Duration.
const maxBudgetSeconds = math.MaxInt64 / int64(time.Second)

// Test seams for the process environment.
var (
	lookupEnv = os.LookupEnv
	setEnv    = os.Setenv
	unsetEnv  = os.Unsetenv
)

var (
	resolveMu sync.Mutex
	// resolved is the deadline this process derived from
	// DVA_TIME_BUDGET_SECONDS; it identifies the exported DVA_DEADLINE value
	// as budget-sourced in this process's reports.
	resolved *Deadline
)

// Deadline is a validated external deadline. Value is the DVA_DEADLINE text
// (the caller's original, or the canonical time derived from a budget); At is
// the parsed instant. Source is Source or BudgetSource (empty means Source);
// Budget is the original DVA_TIME_BUDGET_SECONDS text when that bound it.
type Deadline struct {
	At     time.Time
	Value  string
	Source string
	Budget string
}

// SourceName is the label of the input that set d.
func (d *Deadline) SourceName() string {
	if d.Source == "" {
		return Source
	}
	return d.Source
}

// describe names the binding input in messages; both forms name DVA_DEADLINE.
func (d *Deadline) describe() string {
	if d.Source == ProfileSource {
		return fmt.Sprintf("%s=%s (%s %s)", ProfileSource, d.Budget, Env, d.Value)
	}
	if d.Source == BudgetSource {
		return fmt.Sprintf("%s=%s budget (%s %s)", BudgetEnv, d.Budget, Env, d.Value)
	}
	return Env + " " + d.Value
}

// InvalidBudgetError reports a DVA_TIME_BUDGET_SECONDS value that is set but
// not a positive whole number of seconds.
type InvalidBudgetError struct {
	Value string
}

func (e *InvalidBudgetError) Error() string {
	return fmt.Sprintf("%s=%q is not a positive whole number of seconds such as 600: set it, or unset it", BudgetEnv, e.Value)
}

// ParseBudget accepts a positive decimal integer without sign or spaces.
func ParseBudget(value string) (time.Duration, error) {
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, &InvalidBudgetError{Value: value}
		}
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || seconds <= 0 || seconds > maxBudgetSeconds {
		return 0, &InvalidBudgetError{Value: value}
	}
	return time.Duration(seconds) * time.Second, nil
}

// ResolveBudget converts DVA_TIME_BUDGET_SECONDS, when set, into an absolute
// deadline now+N, keeps the earlier of it and any DVA_DEADLINE (a tie keeps
// the absolute value), exports the result as DVA_DEADLINE and removes
// DVA_TIME_BUDGET_SECONDS from the process environment, so every child
// inherits the absolute deadline and none restarts the clock. The CLI calls it
// first thing; FromEnvironment calls it too, so no path can read the
// environment before the conversion. An invalid budget or DVA_DEADLINE fails.
func ResolveBudget(now time.Time) error {
	resolveMu.Lock()
	defer resolveMu.Unlock()
	return resolveBudgetLocked(now)
}

func resolveBudgetLocked(now time.Time) error {
	raw, present := lookupEnv(BudgetEnv)
	if !present {
		return nil
	}
	budget, err := ParseBudget(raw)
	if err != nil {
		return err
	}
	derived := &Deadline{At: now.Add(budget).UTC(), Source: BudgetSource, Budget: raw}
	derived.Value = derived.Canonical()
	chosen := derived
	if value, ok := lookupEnv(Env); ok {
		at, err := Parse(value)
		if err != nil {
			return err
		}
		if !derived.At.Before(at) {
			chosen = &Deadline{At: at, Value: value, Source: Source}
		}
	}
	if err := setEnv(Env, chosen.Value); err != nil {
		return fmt.Errorf("exporting %s: %w", Env, err)
	}
	if err := unsetEnv(BudgetEnv); err != nil {
		return fmt.Errorf("removing %s: %w", BudgetEnv, err)
	}
	resolved = nil
	if chosen.Source == BudgetSource {
		resolved = chosen
	}
	return nil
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
	// Limit names the binding input (see Deadline.describe); empty means
	// DVA_DEADLINE Value.
	Limit string
}

func (e *ExpiredError) Error() string {
	return fmt.Sprintf("external %s has already passed: refusing to start (external budget exhausted, not verified)", limitText(e.Limit, e.Value))
}

func (e *ExpiredError) Unwrap() error { return context.DeadlineExceeded }

// ExceededError is the cancellation cause when DVA_DEADLINE, rather than a
// DVA-declared timeout, was the binding limit. It matches
// context.DeadlineExceeded so existing timed_out classification still applies.
type ExceededError struct {
	Value string
	// Limit names the binding input (see Deadline.describe); empty means
	// DVA_DEADLINE Value.
	Limit string
}

func (e *ExceededError) Error() string {
	return fmt.Sprintf("external %s reached: it was the binding limit (external budget exhausted, not verified)", limitText(e.Limit, e.Value))
}

func (e *ExceededError) Unwrap() error { return context.DeadlineExceeded }

func limitText(limit, value string) string {
	if limit != "" {
		return limit
	}
	return Env + " " + value
}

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

// FromEnvironment returns the external deadline, nil when neither
// DVA_DEADLINE nor DVA_TIME_BUDGET_SECONDS is set, or an *InvalidError /
// *InvalidBudgetError when a set value is unparseable. A set value is never
// silently ignored. A pending DVA_TIME_BUDGET_SECONDS is converted first (see
// ResolveBudget); the deadline it produced reports BudgetSource.
func FromEnvironment() (*Deadline, error) {
	resolveMu.Lock()
	defer resolveMu.Unlock()
	if err := resolveBudgetLocked(time.Now()); err != nil {
		return nil, err
	}
	value, present := lookupEnv(Env)
	if !present {
		return nil, nil
	}
	at, err := Parse(value)
	if err != nil {
		return nil, err
	}
	if resolved != nil && resolved.Value == value {
		derived := *resolved
		return &derived, nil
	}
	return &Deadline{At: at, Value: value, Source: Source}, nil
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
	return &ExpiredError{Value: d.Value, Limit: d.describe()}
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
// *ExceededError cause. A nil d returns ctx itself and a no-op cancel, so a
// caller without DVA_DEADLINE keeps exactly the context it had (a nil
// ctx.Done() stays nil).
func (d *Deadline) Bound(ctx context.Context) (context.Context, context.CancelFunc) {
	if d == nil {
		return ctx, func() {}
	}
	ctx = context.WithValue(ctx, contextKey{}, d)
	if current, ok := ctx.Deadline(); ok && !current.After(d.At) {
		return context.WithCancel(ctx)
	}
	return context.WithDeadlineCause(ctx, d.At, &ExceededError{Value: d.Value, Limit: d.describe()})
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

// Environ returns env with DVA_DEADLINE set to d.Value and without
// DVA_TIME_BUDGET_SECONDS, so a nested DVA process inherits exactly this
// deadline and never restarts a relative budget. A nil d leaves env as is.
func Environ(env []string, d *Deadline) []string {
	if d == nil {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if !strings.HasPrefix(entry, Env+"=") && !strings.HasPrefix(entry, BudgetEnv+"=") {
			out = append(out, entry)
		}
	}
	return append(out, Env+"="+d.Value)
}
