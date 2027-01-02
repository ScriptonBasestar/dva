package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

var executeReusableOCI = runStep

// runReusableStep runs a step with declared reuse. Reuse planning, lookup,
// post-execution input verification and saving are DVA bookkeeping: they run
// under ctx, bounded by the profile deadline, the caller deadline and
// cancellation, never by the step timeout, which runStep arms around the step
// command alone.
func runReusableStep(ctx context.Context, root string, step config.CIStep, inherited []string, workers int, source string, out io.Writer, startedAt time.Time) (r StepReport, ret error) {
	if step.Reuse == nil {
		return runStep(ctx, root, step, inherited, workers, source, out, startedAt)
	}
	r = StepReport{Name: step.Name, Status: "running", StartedAt: startedAt}
	execute := runStep
	if step.OCI != nil {
		execute = executeReusableOCI
	}
	runtime, _ := ctx.Value(reuseRuntimeKey{}).(reuseRuntime)
	if runtime.fresh {
		_, _ = fmt.Fprintf(out, "ci step %s reuse=BYPASSED reason=fresh\n", step.Name)
		r, ret = execute(ctx, root, step, inherited, workers, source, out, startedAt)
		r.Reuse = &ReuseReport{Disposition: "bypassed", Reason: "fresh"}
		return r, ret
	}
	actualEnv := ciEnv(inherited, step.Environment, workers)
	for _, key := range step.Reuse.UnlessEnvironment {
		if environmentMap(actualEnv)[key] != "" {
			_, _ = fmt.Fprintf(out, "ci step %s reuse=BYPASSED reason=environment:%s\n", step.Name, key)
			r, ret = execute(ctx, root, step, inherited, workers, source, out, startedAt)
			r.Reuse = &ReuseReport{Disposition: "bypassed", Reason: "environment:" + key}
			return r, ret
		}
	}
	plan, err := reuseFor(ctx, root, step, actualEnv)
	if err != nil {
		if step.OCI != nil && ctx.Err() == nil {
			_, _ = fmt.Fprintf(out, "ci step %s reuse=BYPASSED reason=oci-identity-unavailable\n", step.Name)
			r, ret = execute(ctx, root, step, inherited, workers, source, out, startedAt)
			r.Reuse = &ReuseReport{Disposition: "bypassed", Reason: "oci-identity-unavailable"}
			return r, ret
		}
		return reusePreparationFailure(ctx, r, err)
	}
	maxAge, _ := time.ParseDuration(step.Reuse.MaxAge) // config validation guarantees this.
	if err := ctx.Err(); err != nil {
		return reusePreparationFailure(ctx, r, err)
	}
	record, reason := loadReuse(plan, maxAge, time.Now(), root)
	if record == nil && step.OCI == nil && step.Reuse.Scope == "repository" && len(plan.outputs) == 0 {
		flight, waited, err := waitLock(ctx, filepath.Dir(plan.cache), "reuse", plan.key)
		if err != nil {
			return reusePreparationFailure(ctx, r, err)
		}
		defer func() {
			if err := releaseLockChecked(flight); err != nil {
				ret = errors.Join(ret, err)
			}
		}()
		if waited {
			_, _ = fmt.Fprintf(out, "ci step %s checked shared result after waiting for another worktree\n", step.Name)
		}
		// A previous writer may have published between lookup and lock acquisition.
		record, reason = loadReuse(plan, maxAge, time.Now(), root)
		if waited || record != nil {
			current, err := reuseFor(ctx, root, step, actualEnv)
			if err != nil {
				return reuseVerifyFailure(ctx, r, err)
			}
			if current.key != plan.key {
				return reuseVerifyFailure(ctx, r, fmt.Errorf("ci step %q reuse inputs changed while waiting for a shared result", step.Name))
			}
			record, reason = loadReuse(current, maxAge, time.Now(), root)
		}
	}
	if err := ctx.Err(); err != nil {
		return reusePreparationFailure(ctx, r, err)
	}
	if record != nil {
		if step.OCI != nil {
			again, err := reuseFor(ctx, root, step, actualEnv)
			if err != nil || again.key != plan.key {
				_, _ = fmt.Fprintf(out, "ci step %s reuse=BYPASSED reason=oci-identity-changed\n", step.Name)
				r, ret = execute(ctx, root, step, inherited, workers, source, out, startedAt)
				r.Reuse = &ReuseReport{Disposition: "bypassed", Reason: "oci-identity-changed"}
				return r, ret
			}
		}
		_, _ = fmt.Fprintf(out, "ci step %s reuse=REUSED original_run=%s\n", step.Name, record.RunID)
		finishedAt := time.Now()
		r.Status, r.FinishedAt, r.Duration = "succeeded", finishedAt, finishedAt.Sub(startedAt)
		r.Reuse = &ReuseReport{
			Key: plan.key, EngineSHA256: plan.engineSHA256, Disposition: "reused",
			OriginalRunID: record.RunID, FinishedAt: record.FinishedAt, OriginalDuration: record.OriginalDuration,
		}
		return r, nil
	}
	_, _ = fmt.Fprintf(out, "ci step %s reuse=EXECUTED reason=%s\n", step.Name, reason)
	r, ret = execute(ctx, root, step, inherited, workers, source, out, startedAt)
	if r.Reuse == nil {
		r.Reuse = &ReuseReport{Key: plan.key, EngineSHA256: plan.engineSHA256, Disposition: "executed", Reason: reason}
	}
	if ret != nil {
		return r, ret
	}
	if step.OCI != nil && !plan.oci.Matches(r.OCI) {
		return reuseStepFailure(r, &reuseIntegrityError{fmt.Errorf("ci step %q OCI execution identity differs from measured identity", step.Name)})
	}
	if err := ctx.Err(); err != nil {
		return reusePreparationFailure(ctx, r, err)
	}
	after, err := reuseFor(ctx, root, step, actualEnv)
	if err != nil {
		return reuseVerifyFailure(ctx, r, fmt.Errorf("ci step %q verify reuse inputs: %w", step.Name, err))
	}
	if after.key != plan.key {
		if categories := changedReuseCategories(plan, after); len(categories) != 0 {
			if details := changedReuseDetails(plan, after); len(details) != 0 {
				return reuseStepFailure(r, &reuseIntegrityError{fmt.Errorf("ci step %q changed declared reuse inputs during execution (categories: %s; changed: %s)", step.Name, strings.Join(categories, ", "), strings.Join(details, ", "))})
			}
			return reuseStepFailure(r, &reuseIntegrityError{fmt.Errorf("ci step %q changed declared reuse inputs during execution (categories: %s)", step.Name, strings.Join(categories, ", "))})
		}
		return reuseStepFailure(r, &reuseIntegrityError{fmt.Errorf("ci step %q changed declared reuse inputs during execution", step.Name)})
	}
	if err := saveReuse(plan, root, runtime.runID, time.Now(), r.Duration); err != nil {
		return reuseStepFailure(r, &reuseIntegrityError{fmt.Errorf("ci step %q cache successful result: %w", step.Name, err)})
	}
	return r, nil
}

// reusePreparationFailure classifies a failure before or around the step command. A reuse
// probe or input command that the profile or caller deadline kills returns only "signal:
// killed", which does not wrap the context error, so the context is consulted too, as runStep
// does.
func reusePreparationFailure(ctx context.Context, r StepReport, err error) (StepReport, error) {
	r.Error = err.Error()
	r.FinishedAt = time.Now()
	r.Duration = r.FinishedAt.Sub(r.StartedAt)
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		r.Status = "timed_out"
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		r.Status = "canceled"
	default:
		r.Status = "failed"
	}
	return r, err
}

// reuseVerifyFailure classifies a failed post-execution input verification. A deadline or
// cancellation, whether of the parent context or of a probe's or mise's own cap, cut the check
// short: that is a timeout or cancellation, not evidence that the inputs changed. Any other
// failure means the inputs can no longer be shown unchanged, which is an integrity failure.
func reuseVerifyFailure(ctx context.Context, r StepReport, err error) (StepReport, error) {
	if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return reusePreparationFailure(ctx, r, err)
	}
	return reuseStepFailure(r, &reuseIntegrityError{err})
}

func reuseStepFailure(r StepReport, err error) (StepReport, error) {
	r.Status, r.Error, r.FinishedAt = "failed", err.Error(), time.Now()
	r.Duration = r.FinishedAt.Sub(r.StartedAt)
	return r, err
}
