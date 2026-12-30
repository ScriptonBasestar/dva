package cirun

import (
	"context"
	"io"
	"maps"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

const shortLightLimit = 10 * time.Minute

func parallelPoints(p resourceadmission.Policy) bool {
	h, l := p.Weights["heavy"], p.Weights["light"]
	return h > 0 && l > 0 && p.MaxRunning >= 2 && p.MaxHeavy >= 1 && h+l <= resourceadmission.QueuePointShare(p)
}

func (d *drainer) longLocal(r QueueRequestRecord, dc drainConfig) bool {
	return !d.side && dc.class == "heavy" && dc.limits.Timeout >= turnQuantum && dc.shared == nil && r.Executor == "" && r.FederationScope == "" &&
		d.activeIdle == nil && d.warning == nil && d.backfill.id == "" && d.sched.ModeAt(queueNow()) != modeFocus
}

// Only subdivide implicit reservations. When there is no demand, keep the
// entire worker budget and leave unused cores available for late arrivals.
func (d *drainer) reserveLight(r QueueRequestRecord, dc *drainConfig) {
	if !d.longLocal(r, *dc) || !parallelPoints(d.policy) || dc.opts.Profile.Admission.DeclaredCores() != 0 || dc.cores <= 2 {
		return
	}
	if d.policy.WorkerLimit("heavy", "background", dc.cores) > dc.cores-2 {
		rows, err := d.paths.Store.List(false)
		if err != nil || d.lightChoice(rows, r, queueNow(), 2) == nil {
			return
		}
	}
	dc.cores -= 2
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

func (d *drainer) tryLight(ctx context.Context, parent QueueRequestRecord, cores int) bool {
	if ctx.Err() != nil || d.yieldDue() {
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
	if host.Err != nil || !HostGate(d.sched, now, host).Start {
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
// owns a single independent candidate, including its normal admission.
func (d *drainer) alongside(ctx, hostCtx context.Context, r QueueRequestRecord, dc drainConfig, run func() (Report, error)) (Report, error) {
	spare := min(2, resourceadmission.QueueCoreShare()-dc.cores)
	if !d.longLocal(r, dc) || spare < 1 || !parallelPoints(d.policy) {
		return run()
	}
	child := d.lightWorker()
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-timer.C:
				if ctx.Err() != nil || child.tryLight(hostCtx, r, spare) {
					return
				}
				timer.Reset(15 * time.Second)
			}
		}
	}()
	report, err := run()
	close(stop)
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

// ForecastCompanion models the single eligible parallel turn for a future
// reservation. Never infer free cores on an already running lease.
func ForecastCompanion(p resourceadmission.Policy, head QueueRequestRecord, tail []QueueRequestRecord, now time.Time) int {
	e := head.EffectiveEstimate()
	limit, err := time.ParseDuration(e.Timeout)
	if err != nil || limit < turnQuantum || head.State != RequestPending || e.Class != "heavy" || e.Cores < 0 || head.Executor != "" || head.FederationScope != "" || !parallelPoints(p) {
		return -1
	}
	spare := resourceadmission.QueueCoreShare() - e.Cores
	if e.Cores == 0 {
		spare--
	}
	if spare < 1 {
		return -1
	}
	d := drainer{}
	for i := range tail {
		if d.lightChoice([]QueueRequestRecord{tail[i]}, head, now, min(2, spare)) != nil {
			return i
		}
	}
	return -1
}
