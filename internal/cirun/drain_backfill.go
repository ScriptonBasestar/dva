package cirun

import (
	"context"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// A single drain may move one short light job before its first heavy job.
// Only a saturated heavy lane is a reason to do so. The ordinary admission
// provider still owns every grant, including its priority and aging rules.
type backfillTurn struct {
	id    string
	until time.Time
}

func (d *drainer) pendingTurn(ctx context.Context, records []QueueRequestRecord, cutoff, now time.Time, host HostSample) []QueueRequestRecord {
	pending := orderPendingAt(records, cutoff, now)
	// When only the heavy load threshold is exceeded, examine light jobs first.
	// Their own Gate and admission checks still run with a fresh sample.
	if d.sched.ModeAt(now) == modeLoad && host.Err == nil && host.CPUs > 0 &&
		host.Load5/float64(host.CPUs) >= d.sched.Load.MaxLoad5PerCPU &&
		HostGate(d.sched, now, host).Start {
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
	if !d.backfill.until.IsZero() || len(pending) < 2 || pending[0].EffectiveEstimate().Class != "heavy" || d.excluded[pending[0].ID] || !HostGate(d.sched, now, host).Start || d.sched.ModeAt(now) == modeFocus {
		return pending
	}
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	entries, err := resourceadmission.StatusForPolicy(probe, d.paths.Claims, d.policy, d.digest)
	if err != nil || !busyHeavyLane(d.policy, entries) {
		return pending
	}
	index, turn := d.shortTurn(pending, now, host)
	if index > 0 {
		chosen := pending[index]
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
			return i, backfillTurn{id: r.ID, until: until}
		}
	}
	return 0, none
}

// The pinned profile can differ from the intake estimate. Never grant it a
// longer turn. A contention race must not consume the head's admission wait.
func (b backfillTurn) fits(now time.Time, class string, remaining time.Duration) bool {
	return class == "light" && remaining > 0 && !now.Add(remaining).After(b.until)
}
