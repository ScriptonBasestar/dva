package cirun

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

var errCumulativeChanged = errors.New("pending cumulative ranges changed during submission")

func sameRangeGroup(a, b QueueRequestRecord) bool {
	if !a.transferableRequired() || !b.transferableRequired() || !a.targetGroup() || !b.targetGroup() ||
		a.Base == "" || b.Base == "" || !equalEnvStates(a.EnvFiles, b.EnvFiles) {
		return false
	}
	b.Base = a.Base
	return a.sameReplacementScope(b)
}

// Only compare IDs and immutable execution keys of eligible pending rows.
// The locked check must not run Git. A concurrent join, claim or new request
// triggers a fresh plan outside the lock, including a new execution key.
func rangeSnapshot(rows []QueueRequestRecord, next QueueRequestRecord) []string {
	keys := []string{}
	for _, r := range rows {
		if r.ReplacementRetentionReason() == "requires_pair_verification" && sameRangeGroup(r, next) {
			keys = append(keys, r.ID+"/"+r.Key)
		}
	}
	slices.Sort(keys)
	return keys
}

func ancestor(ctx context.Context, r QueueRequestRecord, from, to string) bool {
	r.Head = from
	return queueAncestry(ctx, &r, to) == "ancestor"
}

// Same-HEAD widening and out-of-order submissions need an explicit coverage
// edge. Recheck both pinned declarations and interval containment at lookup.
func cumulativeScope(a, b QueueRequestRecord) bool {
	return a.Base != b.Base && a.RequestedAt.Before(b.RequestedAt) && replayIntent(a) && replayIntent(b) && sameRangeGroup(a, b)
}

func cumulativeCovers(ctx context.Context, a, b QueueRequestRecord, src, dst config.CIProfile) bool {
	return src.QueueRequiredPolicy == "cumulative" && dst.QueueRequiredPolicy == "cumulative" &&
		cumulativeScope(a, b) && ancestor(ctx, a, b.Base, a.Base) && ancestor(ctx, a, a.Base, a.Head) &&
		ancestor(ctx, a, a.Head, b.Head)
}

// Keep the caller's interval separate from the immutable execution inputs.
// This plan is consumed under the queue lock and is never a stored record.
type landedRangePlan struct {
	originalBase, originalHead string
	snapshot                   []string
}

// Compute the union before live/receipt lookup. Never mutate an execution
// key or use an unsubmitted branch tip. Only comparable landed ranges fold.
func (s RequestStore) prepareCumulative(ctx context.Context, in IntakeRequest) (QueueRequestRecord, *IntakeResult, error) {
	r, refusal, err := prepareQueueRequest(ctx, in, nil)
	if err != nil || refusal != nil || in.Policy != "" || !r.transferableRequired() || !r.targetGroup() || r.Base == "" {
		return r, refusal, err
	}
	p, _, ok := evidenceProfile(r, queuedConfig(ctx, r))
	if !ok || p.QueueRequiredPolicy != "cumulative" {
		return r, nil, nil
	}
	rows, err := s.List(true)
	if err != nil {
		failure := storeFailure(err)
		return QueueRequestRecord{}, &failure, nil
	}
	// Honor the original key before widening. A durable, verified link
	// to a live successor returns the original cancellation, never a join.
	for _, prior := range slices.Backward(rows) {
		if prior.Key != r.Key {
			continue
		}
		if prior.ReplacementID() != "" && prior.Head == r.Head && prior.Base == r.Base && sameRangeGroup(prior, r) {
			resolved := s.ResolveSuccessor(ctx, prior.ID)
			if resolved != nil && resolved.ReconnectedFrom == "" &&
				(resolved.EffectiveResult == RequestPending || resolved.EffectiveResult == RequestRunning) {
				result := intakeResult(submitResult{Record: prior, Outcome: submitFinished})
				return r, &result, nil
			}
		}
		break // a newer direct request always wins
	}
	proof, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if !ancestor(proof, r, r.Base, r.Head) {
		return r, nil, nil
	}
	plan := &landedRangePlan{r.Base, r.Head, rangeSnapshot(rows, r)}
	base, head := r.Base, r.Head
	for _, old := range rows {
		if old.ReplacementRetentionReason() != "requires_pair_verification" || !sameRangeGroup(old, r) ||
			!ancestor(proof, old, old.Base, old.Head) {
			continue
		}
		earlier := ancestor(proof, old, old.Base, base)
		if !earlier && !ancestor(proof, old, base, old.Base) {
			continue
		}
		if !ancestor(proof, old, old.Head, head) {
			if !ancestor(proof, old, head, old.Head) {
				continue
			}
			head = old.Head
		}
		if earlier {
			base = old.Base
		}
	}
	if proof.Err() != nil {
		return QueueRequestRecord{}, nil, proof.Err()
	}
	if base == r.Base && head == r.Head {
		r.rangePlan = plan
		return r, nil, nil
	}
	return plan.prepareExecution(ctx, in, r, base, head)
}

// prepareQueueRequest already validated the submitting checkout against its
// own head. Resolve the execution as a pinned Git input, never as a claim
// that the submitting worktree is at a different, later commit.
func (plan *landedRangePlan) prepareExecution(ctx context.Context, in IntakeRequest, original QueueRequestRecord, base, head string) (QueueRequestRecord, *IntakeResult, error) {
	in.Head, in.Base, in.CheckDirty = head, base, false
	next, refusal, err := prepareQueueRequest(ctx, in, nil)
	if err != nil || refusal != nil {
		return next, refusal, err
	}
	if !sameRangeGroup(original, next) || next.Head != head || next.Base != base {
		return QueueRequestRecord{}, nil, errors.New("queue inputs changed while preparing cumulative range")
	}
	next.rangePlan = plan
	return next, nil, nil
}
