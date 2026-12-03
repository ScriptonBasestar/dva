package cirun

import (
	"context"
	"fmt"
	"time"

	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// bindExternalDeadline applies the caller-owned DVA_DEADLINE to a CI run. An
// invalid or already expired value is refused before anything starts. A live
// value bounds parent, so the admission wait, the profile timeout, a child
// composition grant and every step timeout all become min(own budget,
// DVA_DEADLINE) through ordinary context derivation; DVA keeps owning process
// group termination and cleanup. Steps and nested DVA runs receive exactly the
// caller's value, and step configuration cannot set it (reserved key), so the
// deadline can only shorten a budget.
func bindExternalDeadline(parent context.Context, opts *Options) (context.Context, context.CancelFunc, error) {
	ext, err := deadline.Start(time.Now())
	if err != nil {
		return parent, func() {}, err
	}
	if opts.Profile.EndToEndTimeout != "" {
		budget, err := time.ParseDuration(opts.Profile.EndToEndTimeout)
		if err != nil || budget <= 0 {
			return parent, func() {}, fmt.Errorf("invalid end_to_end_timeout %q", opts.Profile.EndToEndTimeout)
		}
		startedAt := opts.StartedAt
		if startedAt.IsZero() {
			startedAt = time.Now()
		}
		candidate := &deadline.Deadline{At: startedAt.Add(budget).UTC(), Source: deadline.ProfileSource, Budget: opts.Profile.EndToEndTimeout}
		candidate.Value = candidate.Canonical()
		if ext == nil || candidate.At.Before(ext.At) {
			ext = candidate
		}
		if err := ext.Check(time.Now()); err != nil {
			return parent, func() {}, err
		}
	}
	ctx, cancel := ext.Bound(parent)
	// Environ also drops DVA_TIME_BUDGET_SECONDS, so no step restarts the clock.
	opts.Env = deadline.Environ(opts.Env, ext)
	return ctx, cancel, nil
}

// withGrantDeadline applies an inherited composition grant deadline. When
// DVA_DEADLINE ends at or before the grant, the existing context already ends
// first and keeps DVA_DEADLINE as the reported cause; a tie therefore names the
// caller's deadline, which is the one the parent derived the grant from.
func withGrantDeadline(ctx context.Context, grant time.Time) (context.Context, context.CancelFunc) {
	if ext := deadline.FromContext(ctx); ext != nil && !grant.Before(ext.At) {
		return context.WithCancel(ctx)
	}
	return context.WithDeadline(ctx, grant)
}

// externalDeadlineReport is the receipt record of DVA_DEADLINE for ctx, or nil
// when the caller set none. Binding is true when DVA_DEADLINE, not a DVA-declared
// timeout, ended the run or the step that failed it.
func externalDeadlineReport(ctx context.Context, retErr error) *ExternalDeadline {
	ext := deadline.FromContext(ctx)
	if ext == nil {
		return nil
	}
	report := &ExternalDeadline{Value: ext.Value, Canonical: ext.Canonical(), Source: ext.SourceName(), Binding: deadline.Binding(ctx, retErr)}
	if ext.SourceName() == deadline.ProfileSource {
		report.ProfileTimeout = ext.Budget
	} else {
		report.Budget = ext.Budget
	}
	return report
}
