package cirun

import (
	"context"
	"io"
	"maps"
	"math"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

const shortLightLimit = 10 * time.Minute

func parallelPoints(p resourceadmission.Policy) bool {
	return resourceadmission.QueuePairFits(p)
}

func (d *drainer) localHeavy(r QueueRequestRecord, dc drainConfig) bool {
	return !d.side && dc.class == "heavy" && dc.limits.Timeout > 0 && dc.shared == nil && r.Executor == "" && r.FederationScope == "" &&
		d.activeIdle == nil && d.warning == nil && d.backfill.id == "" && d.sched.ModeAt(queueNow()) != modeFocus
}

// Keep room for arrivals even when the heavy starts on an empty queue.
// An explicit declaration reserves exactly the requested number of cores.
func (d *drainer) reserveLight(r QueueRequestRecord, dc *drainConfig) {
	if !d.localHeavy(r, *dc) || !parallelPoints(d.policy) || dc.opts.Profile.Admission.DeclaredCores() != 0 || dc.cores < 2 {
		return
	}
	dc.cores -= lightReserve(dc.cores)
}

func lightReserve(cores int) int { return min(2, cores/2) }

// Before admission zero denotes an implicit heavy reservation. After
// admission callers pass its actual positive core count.
func companionCores(p resourceadmission.Policy, heavy int) int {
	if !parallelPoints(p) || heavy < 0 {
		return 0
	}
	share := resourceadmission.QueueCoreShare()
	if heavy == 0 {
		return lightReserve(share)
	}
	return max(0, min(2, share-heavy))
}

func (d *drainer) companionStopped() bool {
	return d.selectCtx != nil && d.selectCtx.Err() != nil
}

func (d *drainer) lightChoice(rows []QueueRequestRecord, parent QueueRequestRecord, now time.Time, cores int) *QueueRequestRecord {
	return d.chooseLight(rows, parent, now, cores, false)
}

func (d *drainer) chooseLight(rows []QueueRequestRecord, parent QueueRequestRecord, now time.Time, cores int, record bool) *QueueRequestRecord {
	for _, r := range orderPendingAt(rows, time.Time{}, now) {
		e := r.EffectiveEstimate()
		if e.Class != "light" {
			continue
		}
		reason := ""
		switch {
		case r.CommonDir == "":
			reason = "missing_repo"
		case r.CommonDir == parent.CommonDir:
			reason = "same_repo"
		case r.Key == parent.Key:
			reason = "same_key"
		case d.excluded[r.ID]:
			reason = "excluded"
		case r.Executor != "" || r.FederationScope != "":
			reason = "remote"
		case e.Cores < 0 || max(1, e.Cores) > cores:
			reason = "cores"
		case queueDebounceUntil(r).After(now):
			reason = "debounce"
		case r.timeoutRetryAt(now).After(now):
			reason = "retry"
		default:
			if deadline, err := r.expirationDeadline(); err != nil || !deadline.IsZero() && !deadline.After(now) {
				reason = "expiry"
			} else if limit, err := time.ParseDuration(e.Timeout); err != nil || limit <= 0 || limit > shortLightLimit {
				reason = "timeout"
			}
		}
		if reason == "" {
			return &r
		}
		if record {
			d.observeLight("reject_"+reason, parent.ID, r.ID)
		}
	}
	return nil
}

func (d *drainer) lightWorker() *drainer {
	opts := d.opts
	opts.Output = io.Discard
	return &drainer{observer: d.observer, side: true, opts: opts, paths: d.paths, dirs: d.dirs, policy: d.policy, digest: d.digest, sched: d.sched, state: d.state, receipts: d.receipts, env: maps.Clone(d.env), excluded: maps.Clone(d.excluded), retainedAt: map[string]int{}}
}

// A companion starts only light work. Keep strict pressure and swap checks
// even when ordinary light requests qualify for recovery.
func (s *Schedule) permitsCompanion(now time.Time, host HostSample) bool {
	return s.companionRefusal(now, host) == ""
}
func (s *Schedule) companionRefusal(now time.Time, host HostSample) string {
	switch {
	case host.Err != nil || host.CPUs < 1 || host.Load5 < 0 || math.IsNaN(host.Load5) || math.IsInf(host.Load5, 0) || host.SwapUsed < 0:
		return "unavailable"
	case host.SwapUsed >= s.Load.MaxSwapUsedBytes:
		return "swap"
	case s.ModeAt(now) == modeFocus:
		return "focus"
	case host.pressureReason != nil && host.pressureReason() != "":
		return "pressure"
	}
	if gate := HostGate(s, now, host); !gate.Start {
		return QueueReasonGroup(gate.Reason)
	}
	return ""
}

func (d *drainer) tryLight(ctx context.Context, parent QueueRequestRecord, cores int) bool {
	if ctx.Err() != nil || d.yieldDue() || d.companionStopped() {
		return true
	}
	rows, err := d.paths.Store.List(false)
	if err != nil {
		d.sideResult = stopWith(DrainStoreError, err)
		return true
	}
	now := queueNow()
	r := d.chooseLight(rows, parent, now, cores, true)
	if r == nil {
		d.observeLight("no_candidate", parent.ID, "")
		return false
	}
	event := func(reason string) { d.observeLight(reason, parent.ID, r.ID) }
	if d.sched.ModeAt(now) == modeFocus {
		event("reject_focus")
		return false
	}
	host := d.liveSample(ctx)
	if reason := d.sched.companionRefusal(now, host); reason != "" {
		event("reject_" + reason)
		return false
	}
	if reason, critical := pressureProbe(ctx); critical || reason != "" {
		event("reject_pressure")
		return false
	}
	d.backfill = backfillTurn{id: r.ID, class: "light", until: now.Add(turnQuantum)}
	if d.stageLease != nil {
		limit, _ := time.ParseDuration(r.EffectiveEstimate().Timeout)
		if !now.Add(limit).Before(d.stageUntil) {
			event("reject_stage_window")
			return false
		}
		d.backfill.until = d.stageUntil
	}
	if d.companionStopped() {
		event("reject_parent_ended")
		return false
	}
	d.lightHold = ""
	event("selected")
	d.setFilterHost(host)
	d.sideResult = d.candidate(ctx, *r)
	switch d.sideResult.kind {
	case outcomeRan:
		event("ran")
	case outcomeHeld:
		if d.lightHold == "" {
			event("held")
		} else {
			event("held_" + d.lightHold)
		}
	case outcomeDone:
		event("settled")
	case outcomeStop:
		event("stop_" + d.sideResult.state)
	}
	return true
}

func (d *drainer) collectLight(child *drainer) {
	for _, r := range child.retained {
		d.retain(r)
	}
	maps.Copy(d.excluded, child.excluded)
	a, b := &d.doc.Processed, child.doc.Processed
	a.Ran += b.Ran
	a.Held += b.Held
	a.Skipped += b.Skipped
	a.Joined += b.Joined
	if d.doc.HoldReasons == nil {
		d.doc.HoldReasons = map[string]int{}
	}
	for k, n := range child.doc.HoldReasons {
		d.doc.HoldReasons[k] += n
	}
	d.sideResult = child.sideResult
}

// Only the coordinator may recover, expire or clean the queue. A sibling
// runs at most one light at a time. Stop selecting when the heavy ends,
// but let a claimed light settle under the host watchdog.
func (d *drainer) alongside(ctx, hostCtx context.Context, r QueueRequestRecord, dc drainConfig, parentID string, run func() (Report, error)) (Report, error) {
	spare := companionCores(d.policy, dc.cores)
	if !d.localHeavy(r, dc) || spare < 1 {
		if dc.class == "heavy" {
			if spare < 1 {
				d.observeLight("no_spare", r.ID, "")
			} else {
				d.observeLight("ineligible_heavy", r.ID, "")
			}
		}
		return run()
	}
	child := d.lightWorker()
	child.companionOf = parentID
	if d.observer != nil {
		d.observer.parent.Store(&shadowParent{id: parentID, key: r.Key, common: r.CommonDir, spare: spare})
	}
	selection, stop := context.WithCancel(ctx)
	child.selectCtx = selection
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(0)
		defer timer.Stop()
		// A held candidate must not monopolize the light lane or be retried
		// in a tight loop. Keep these exclusions local to this heavy run.
		held := map[string]time.Time{}
		defer func() {
			for id := range held {
				delete(child.excluded, id)
			}
		}()
		var watch arrivalWatch
		scan := true
		for {
			select {
			case <-selection.Done():
				return
			case <-timer.C:
				if child.companionStopped() || hostCtx.Err() != nil || child.yieldDue() {
					return
				}
				now := time.Now()
				for id, until := range held {
					if !now.Before(until) {
						delete(held, id)
						delete(child.excluded, id)
						scan = true
					}
				}
				// A store write wakes new candidates, never an early retry of
				// a contended one. After real work, inspect the next row now.
				if !watch.due(child.paths.Store.Dir, now) && !scan {
					timer.Reset(time.Second)
					continue
				}
				child.backfill = backfillTurn{}
				scan = child.tryLight(hostCtx, r, spare)
				if !scan {
					timer.Reset(time.Second)
					continue
				}
				if child.sideResult.kind == outcomeStop || child.backfill.id == "" {
					return
				}
				if child.sideResult.kind == outcomeHeld && !child.excluded[child.backfill.id] {
					held[child.backfill.id] = time.Now().Add(queueRescan)
					child.excluded[child.backfill.id] = true
				}
				timer.Reset(0)
			}
		}
	}()
	report, err := run()
	if d.observer != nil {
		d.observer.parent.Store(nil)
	}
	stop()
	<-done
	d.collectLight(child)
	return report, err
}

// Never move a short job ahead of an urgent or already aged long job.
func (d *drainer) exclusiveLongHead(head QueueRequestRecord, now time.Time) bool {
	e := head.EffectiveEstimate()
	limit, err := time.ParseDuration(e.Timeout)
	return err == nil && limit >= turnQuantum && !head.WaitStart().IsZero() && queuePriorityAt(head, now) < 3 && now.Sub(head.WaitStart()) < turnQuantum && !queueDebounceUntil(head).After(now) && d.policy.Weights["light"] > 0
}

// ForecastCompanion models the first eligible parallel turn for a future
// reservation. Never infer free cores on an already running lease.
func ForecastCompanion(p resourceadmission.Policy, head QueueRequestRecord, tail []QueueRequestRecord, now time.Time) int {
	e := head.EffectiveEstimate()
	limit, err := time.ParseDuration(e.Timeout)
	if err != nil || limit <= 0 || head.State != RequestPending || e.Class != "heavy" || e.Cores < 0 || head.Executor != "" || head.FederationScope != "" {
		return -1
	}
	spare := companionCores(p, e.Cores)
	if spare < 1 {
		return -1
	}
	d := drainer{}
	for i := range tail {
		if d.lightChoice([]QueueRequestRecord{tail[i]}, head, now, spare) != nil {
			return i
		}
	}
	return -1
}
