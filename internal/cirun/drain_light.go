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
	for _, r := range orderPendingAt(rows, time.Time{}, now) {
		e := r.EffectiveEstimate()
		if r.CommonDir == "" || r.CommonDir == parent.CommonDir || r.Key == parent.Key || d.excluded[r.ID] || r.Executor != "" || r.FederationScope != "" ||
			e.Class != "light" || e.Cores < 0 || max(1, e.Cores) > cores || queueDebounceUntil(r).After(now) || r.timeoutRetryAt(now).After(now) {
			continue
		}
		if deadline, err := r.expirationDeadline(); err != nil || !deadline.IsZero() && !deadline.After(now) {
			continue
		}
		if limit, err := time.ParseDuration(e.Timeout); err == nil && limit > 0 && limit <= shortLightLimit {
			return &r
		}
	}
	return nil
}

func (d *drainer) lightWorker() *drainer {
	opts := d.opts
	opts.Output = io.Discard
	return &drainer{side: true, opts: opts, paths: d.paths, dirs: d.dirs, policy: d.policy, digest: d.digest, sched: d.sched, state: d.state, receipts: d.receipts, env: maps.Clone(d.env), excluded: maps.Clone(d.excluded), retainedAt: map[string]int{}}
}

// A companion starts only light work. Keep strict pressure and swap checks
// even when ordinary light requests qualify for recovery.
func (s *Schedule) permitsCompanion(now time.Time, host HostSample) bool {
	if host.Err != nil || host.CPUs < 1 || host.Load5 < 0 || math.IsNaN(host.Load5) || math.IsInf(host.Load5, 0) ||
		host.SwapUsed < 0 || host.SwapUsed >= s.Load.MaxSwapUsedBytes || s.ModeAt(now) == modeFocus {
		return false
	}
	if host.pressureReason != nil && host.pressureReason() != "" {
		return false
	}
	return HostGate(s, now, host).Start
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
	r := d.lightChoice(rows, parent, now, cores)
	if r == nil || d.sched.ModeAt(now) == modeFocus {
		return false
	}
	host := d.liveSample(ctx)
	if !d.sched.permitsCompanion(now, host) {
		return false
	}
	if reason, critical := pressureProbe(ctx); critical || reason != "" {
		return false
	}
	d.backfill = backfillTurn{id: r.ID, class: "light", until: now.Add(turnQuantum)}
	if d.stageLease != nil {
		limit, _ := time.ParseDuration(r.EffectiveEstimate().Timeout)
		if !now.Add(limit).Before(d.stageUntil) {
			return false
		}
		d.backfill.until = d.stageUntil
	}
	if d.companionStopped() {
		return false
	}
	d.setFilterHost(host)
	d.sideResult = d.candidate(ctx, *r)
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
		return run()
	}
	child := d.lightWorker()
	child.companionOf = parentID
	selection, stop := context.WithCancel(ctx)
	child.selectCtx = selection
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(0)
		defer timer.Stop()
		// A held candidate must not monopolize the light lane or be retried
		// in a tight loop. Keep these exclusions local to this heavy run.
		held := map[string]bool{}
		resetHolds := func() {
			for id := range held {
				delete(child.excluded, id)
			}
			clear(held)
		}
		defer resetHolds()
		for {
			select {
			case <-selection.Done():
				return
			case <-timer.C:
				if child.companionStopped() || hostCtx.Err() != nil || child.yieldDue() {
					return
				}
				child.backfill = backfillTurn{}
				if !child.tryLight(hostCtx, r, spare) {
					// Reconsider temporary contention after the next poll.
					resetHolds()
					timer.Reset(15 * time.Second)
					continue
				}
				if child.sideResult.kind == outcomeStop || child.backfill.id == "" {
					return
				}
				if child.sideResult.kind == outcomeHeld && !child.excluded[child.backfill.id] {
					held[child.backfill.id] = true
					child.excluded[child.backfill.id] = true
				}
				timer.Reset(0)
			}
		}
	}()
	report, err := run()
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
