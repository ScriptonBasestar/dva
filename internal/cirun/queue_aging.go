package cirun

import (
	"context"
	"os"
	"time"
)

// WaitStart includes only an earlier wait inherited from a proven predecessor.
func (r *QueueRequestRecord) WaitStart() time.Time {
	if !r.FirstQueuedAt.IsZero() && r.FirstQueuedAt.Before(r.RequestedAt) {
		return r.FirstQueuedAt
	}
	return r.RequestedAt
}

func (r *QueueRequestRecord) turnStart() time.Time {
	if !r.RetryQueuedAt.IsZero() {
		return r.RetryQueuedAt
	}
	return r.WaitStart()
}
func (r *QueueRequestRecord) overdueAt(now time.Time) bool {
	start := r.turnStart()
	return !start.IsZero() && now.Sub(start) >= 24*time.Hour
}

func overdueIdle(r QueueRequestRecord, now time.Time) bool {
	if r.WaitStart().IsZero() || now.Sub(r.WaitStart()) < 24*time.Hour || r.UID != os.Getuid() || r.Executor != "" || r.CommonDir == "" || r.Head == "" || r.Fresh || r.QueuePurpose != "optional" {
		return false
	}
	// A legacy feedback request may not have opted into replacement.
	// Qualify the original request only. Never change its replacement group.
	if r.QueuePolicy == "" && r.ReplacementOff == replacementOffPolicy {
		r.QueuePolicy = "latest-pending"
	} else if r.QueuePolicy != "latest-pending" || !r.replacementEnabled() {
		return false
	}
	return r.replaceableHistory()
}

// Neither a profile name nor absence of a shell variable in a command proves
// that nested tools ignore the base. Require consent in both pinned profiles.
func independentBases(a, b QueueRequestRecord) bool {
	return a.replaceablePurpose() && b.replaceablePurpose() && (a.QueuePurpose != "required" || b.QueuePurpose == "required") && a.BaseIndependent && b.BaseIndependent && !a.CoverageBaseBound &&
		a.QueuePolicy == "latest-pending" && b.QueuePolicy == "latest-pending" && !a.Fresh && !b.Fresh &&
		a.Executor == "" && b.Executor == "" && a.FederationScope == "" && b.FederationScope == ""
}

// OptionalRetention counts one reason per pending optional request. Compare
// all later candidates before reporting a mismatch. Bound Git observations;
// a matching pair is never permission to alter the queue.
func OptionalRetention(rows []QueueRequestRecord) map[string]int {
	counts := map[string]int{}
	visitOptionalRetention(context.Background(), rows, func(_ string, reason string) { counts[reason]++ })
	return counts
}

func visitOptionalRetention(parent context.Context, rows []QueueRequestRecord, visit func(string, string)) {
	groups := map[reviewScope][]*QueueRequestRecord{}
	for i := range rows {
		r := &rows[i]
		if r.State != RequestPending || r.QueuePurpose != "optional" {
			continue
		}
		k := r.reviewScope()
		k.top, k.base = "", ""
		groups[k] = append(groups[k], r)
	}
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	for _, group := range groups {
		for _, r := range group {
			visit(r.ID, retainedOptional(ctx, r, group))
		}
	}
}

func retainedOptional(ctx context.Context, r *QueueRequestRecord, group []*QueueRequestRecord) string {
	switch {
	case r.Fresh:
		return "fresh"
	case r.QueuePolicy == "all":
		return "preserve_all"
	case r.Executor != "" || r.FederationScope != "":
		return "external"
	case r.LiveJoins == nil || *r.LiveJoins != 0:
		return "joined_or_unknown"
	case r.UID != os.Getuid():
		return "different_owner"
	}
	copy := *r
	if copy.QueuePolicy == "" && copy.ReplacementOff == replacementOffPolicy {
		copy.QueuePolicy = "latest-pending"
	}
	if !copy.replaceableHistory() {
		return "execution_or_hold_history"
	}
	stage := 0
	for _, n := range group {
		if !n.RequestedAt.After(r.RequestedAt) || n.Head == r.Head {
			continue
		}
		stage = max(stage, 1)
		if n.Base != r.Base && !independentBases(*r, *n) {
			continue
		}
		stage = max(stage, 2)
		if n.QueueSeries != r.QueueSeries {
			continue
		}
		stage = max(stage, 3)
		if !equalEnvStates(n.EnvFiles, r.EnvFiles) {
			continue
		}
		stage = max(stage, 4)
		if n.Fresh || n.QueuePolicy == "all" || n.LiveJoins == nil || *n.LiveJoins != 0 || n.Attempts != 0 || n.Executor != "" || n.FederationScope != "" {
			continue
		}
		stage = max(stage, 5)
		switch queueAncestry(ctx, r, n.Head) {
		case "ancestor":
			if r.QueueSeries != "" {
				return "explicit_series"
			}
			return "target_or_policy_recheck"
		case "unknown":
			stage = 6
		}
	}
	return [...]string{"no_newer_scope", "base_mismatch", "series_mismatch", "environment_mismatch", "successor_protected", "not_ancestor", "ancestry_unverified"}[stage]
}
