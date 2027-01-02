package cirun

import (
	"context"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// A single drain may move one short light job before its first heavy job.
// A saturated lane or a long exclusive reservation can delay light work. The ordinary admission
// provider still owns every grant, including its priority and aging rules.
type backfillTurn struct {
	id    string
	class string
	until time.Time
}

func (d *drainer) pendingTurn(ctx context.Context, records []QueueRequestRecord, cutoff, now time.Time, host HostSample) []QueueRequestRecord {
	// orderPendingAt compacts records in place. Read history first.
	longFinished := lastLongTurn(records, cutoff)
	if d.backfill.class == "heavy" {
		d.backfill = backfillTurn{}
	}
	pending := d.remainingScan(orderPendingAt(records, cutoff, now))
	// When CPU load holds heavy work, examine eligible light jobs first.
	// Their own Gate and admission checks still run with a fresh sample.
	mode := d.sched.ModeAt(now)
	if (mode == modeLoad || d.sched.focusAdmission(mode)) &&
		QueueHostGate(d.sched, now, host, pending).Start &&
		d.sched.Gate(now, true, 0, host).preclaimHold == holdCPULoad {
		light := make([]QueueRequestRecord, 0, len(pending))
		other := make([]QueueRequestRecord, 0, len(pending))
		for _, rec := range pending {
			if rec.EffectiveEstimate().Class == "light" {
				light = append(light, rec)
			} else {
				other = append(other, rec)
			}
		}
		return append(light, other...)
	}
	if len(pending) < 2 {
		return pending
	}
	decision := ShortTurnDecision{At: now, Head: pending[0].ID}
	if d.sched.ModeAt(now) == modeOpen {
		defer func() { d.doc.ShortTurns = append(d.doc.ShortTurns, decision) }()
	}
	switch {
	case !d.backfill.until.IsZero():
		decision.Reason = "light_turn_used"
	case pending[0].EffectiveEstimate().Class != "heavy" || d.excluded[pending[0].ID]:
		decision.Reason = "ineligible_head"
	case !QueueHostGate(d.sched, now, host, pending).Start || d.sched.ModeAt(now) == modeFocus:
		decision.Reason = "host_gate"
	}
	if decision.Reason != "" {
		return pending
	}
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	entries, err := resourceadmission.StatusForPolicy(probe, d.paths.Claims, d.policy, d.digest)
	if err != nil {
		decision.Reason = "resource_status_error"
		return pending
	}
	var index int
	var turn backfillTurn
	switch {
	case len(entries) == 0 && companionCores(d.policy, pending[0].EffectiveEstimate().Cores) == 0 && d.exclusiveLongHead(pending[0], now):
		index, turn = d.shortTurn(pending, now, host)
		decision.Reason = "exclusive_heavy"
		if index > 0 {
			decision.Reason = "selected_light"
		}
	case busyHeavyLane(d.policy, entries):
		index, turn = d.shortTurn(pending, now, host)
		decision.Reason = "heavy_lane_busy"
		if index > 0 {
			decision.Reason = "selected_light"
		}
	case len(entries) == 0 && !longFinished.IsZero() && d.sched.ModeAt(now) == modeOpen:
		index, turn, decision.Reason = d.heavyTurn(pending, now, longFinished, host)
	case len(entries) != 0:
		decision.Reason = "resources_in_use"
	default:
		decision.Reason = "no_prior_long_turn"
	}
	if index > 0 {
		chosen := pending[index]
		decision.Selected = chosen.ID
		copy(pending[1:index+1], pending[:index])
		pending[0] = chosen
		d.backfill = turn
	}
	return pending
}

// Only ordinary (non-queue) running claims are considered. A queue claim,
// quarantine, waiter or uncertain sample keeps the original order.
func busyHeavyLane(p resourceadmission.Policy, entries []resourceadmission.StatusEntry) bool {
	if p.MaxHeavy < 1 || len(entries) >= p.MaxRunning || p.Weights["light"] <= 0 {
		return false
	}
	heavy, free := 0, p.Capacity
	for _, e := range entries {
		if e.State != "running" || e.Liveness != "held" || e.Pool != "" || p.Weights[e.Class] <= 0 {
			return false
		}
		if e.Class == "heavy" {
			heavy++
		}
		free -= p.Weights[e.Class]
	}
	return heavy == p.MaxHeavy && free >= p.Weights["light"]
}

func (d *drainer) shortTurn(pending []QueueRequestRecord, now time.Time, host HostSample) (int, backfillTurn) {
	none := backfillTurn{}
	head := pending[0]
	age, err := time.ParseDuration(d.policy.AgingInterval)
	if err != nil || age <= 0 || head.timeoutRetryAt(now).After(now) {
		return 0, none
	}
	limits, err := estimateLimits(head.EffectiveEstimate())
	if err != nil {
		return 0, none
	}
	// Preserve the head's complete window and any operator yield reservation.
	until := now.Add(min(age, d.sched.MinWaitPeriod()))
	if !d.opts.YieldAt.IsZero() && !until.Before(d.opts.YieldAt) {
		return 0, none
	}
	for _, at := range []time.Time{now, until} {
		pick, err := d.pick(at, true, limits, host)
		if err != nil || !pick.Start || pick.Mode != d.sched.ModeAt(now) {
			return 0, none
		}
	}
	for i := 1; i < len(pending); i++ {
		r := pending[i]
		if queuePriorityAt(r, now) < queuePriorityAt(head, now) || queueDebounceUntil(r).After(now) {
			continue
		}
		e := r.EffectiveEstimate()
		if d.excluded[r.ID] || e.Class != "light" || e.Cores < 0 || r.timeoutRetryAt(now).After(now) {
			continue
		}
		if resourceadmission.CheckQueueShare(d.policy, "light", resourceadmission.QueueCores("light", e.Cores)) != nil {
			continue
		}
		light, err := estimateLimits(e)
		if err != nil {
			continue
		}
		pick, err := d.pick(now, false, light, host)
		if err == nil && pick.Start && now.Add(pick.Remaining).Before(until) {
			return i, backfillTurn{id: r.ID, class: "light", until: until}
		}
	}
	return 0, none
}

// The pinned profile can differ from the intake estimate. Never grant it a
// longer turn. A contention race must not consume the head's admission wait.
func (b backfillTurn) fits(now time.Time, class string, remaining time.Duration) bool {
	return class != "" && class == b.class && remaining > 0 && !now.Add(remaining).After(b.until)
}

// Use the same quantum as queue priority aging. A retry or uncertain result
// consumes the previous opportunity but cannot earn another one.
const turnQuantum = 15 * time.Minute

func lastLongTurn(records []QueueRequestRecord, cutoff time.Time) time.Time {
	var latest time.Time
	var last *QueueRequestRecord
	for i := range records {
		r := &records[i]
		if r.Attempts == 0 || r.Reason == ReasonJoined {
			continue
		}
		end := r.FinishedAt
		if r.RetryQueuedAt.After(end) {
			end = r.RetryQueuedAt
		}
		if end.IsZero() || end.Before(cutoff) || end.Before(latest) {
			continue
		}
		// Ambiguous completion order cannot authorize a bypass.
		last = nil
		if end.After(latest) {
			last = r
		}
		latest = end
	}
	if last == nil || (last.State != RequestPass && last.State != RequestFail) ||
		last.Attempts != 1 || last.EffectiveEstimate().Class != "heavy" ||
		last.FirstClaimedAt.IsZero() || latest.Sub(last.FirstClaimedAt) < turnQuantum {
		return time.Time{}
	}
	limits, err := estimateLimits(last.EffectiveEstimate())
	if err != nil || limits.Timeout <= turnQuantum {
		return time.Time{}
	}
	return latest
}

// Spend at most one short turn between long jobs. Only consider the first
// request per repository in the existing aged priority order.
func (d *drainer) heavyTurn(rows []QueueRequestRecord, now, finished time.Time, host HostSample) (int, backfillTurn, string) {
	head := rows[0]
	none := backfillTurn{}
	until := now.Add(turnQuantum)
	limits, err := estimateLimits(head.EffectiveEstimate())
	switch {
	case err != nil || limits.Timeout <= turnQuantum:
		return 0, none, "head_not_long"
	case head.timeoutRetryAt(now).After(now) || queueDebounceUntil(head).After(now):
		return 0, none, "head_deferred"
	case head.QueuePriority == "urgent" || head.overdueAt(now):
		return 0, none, "urgent_head"
	case head.CommonDir == "" || head.RequestedAt.After(finished) || finished.After(now):
		return 0, none, "ineligible_head"
	case !d.opts.YieldAt.IsZero():
		return 0, none, "yield_reserved"
	case d.sched.ModeAt(until) != modeOpen:
		return 0, none, "window_boundary"
	}
	if pick, err := d.pick(until, true, limits, host); err != nil || !pick.Start {
		return 0, none, "head_does_not_fit"
	}
	seen := map[string]bool{head.CommonDir: true}
	for i := 1; i < len(rows); i++ {
		r := rows[i]
		if queuePriorityAt(r, now) != queuePriorityAt(head, now) || r.EffectiveEstimate().Class != "heavy" {
			break
		}
		if seen[r.CommonDir] || r.CommonDir == "" {
			continue
		}
		seen[r.CommonDir] = true
		if d.excluded[r.ID] || r.Attempts != 0 || r.RequestedAt.IsZero() ||
			now.Sub(r.RequestedAt) < turnQuantum || r.RequestedAt.After(finished) || queueDebounceUntil(r).After(now) {
			continue
		}
		short, err := estimateLimits(r.EffectiveEstimate())
		if err != nil || short.Timeout > 10*time.Minute {
			continue
		}
		pick, err := d.pick(now, true, short, host)
		if err == nil && pick.Start && pick.Remaining < turnQuantum {
			return i, backfillTurn{id: r.ID, class: "heavy", until: until}, "selected_heavy"
		}
	}
	return 0, none, "no_eligible_short"
}
