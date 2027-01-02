package cirun

import (
	"context"
	"math"
	"os"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

var recoveryIdle = probeIdle

var recoveryTicks = func(period time.Duration) (<-chan time.Time, func()) {
	ticker := time.NewTicker(period)
	return ticker.C, ticker.Stop
}

func beginIdleStream(d *drainer, ctx context.Context, mode string, now time.Time, records []QueueRequestRecord) (*idleProof, <-chan idlePoint, context.CancelFunc) {
	streamCtx, cancel := context.WithCancel(ctx)
	proof, points := beginIdle(d, streamCtx, mode, now, records)
	return proof, points, cancel
}

// A backlog in the summary's one-hour bucket warrants observing a full
// load5 interval. Do not lengthen a deliberately shorter retry period.
// A stable-swap observation also needs more than one minute for its baseline.
func (d *drainer) recoveryBudget(mode string, now time.Time, records []QueueRequestRecord) time.Duration {
	short := min(time.Minute, d.sched.RetryPeriod())
	// A transient warning can mask the CPU hold in an async focus window.
	// Give a ready, aged heavy queue the same observation budget.
	focusCPU := d.sched.focusAdmission(mode) && d.canRecheckLoad(now, d.host, records)
	if short >= time.Minute && d.idleEnabled() && d.observeSwapIdle(mode, now, records) {
		return 5 * time.Minute
	}
	if mode == modeFocus && !focusCPU && short >= time.Minute && d.observeHeavyWarning(now, d.host, records) {
		return 5 * time.Minute
	}
	if (mode != modeLoad && !focusCPU) || short < time.Minute {
		return short
	}
	for i := range records {
		r := &records[i]
		if r.State != RequestPending || d.excluded[r.ID] || r.timeoutRetryAt(now).After(now) {
			continue
		}
		since := r.RequestedAt
		if !r.RetryQueuedAt.IsZero() {
			since = r.RetryQueuedAt
		} else if r.Attempts > 0 {
			// Old records may not tell us how long this retry has waited.
			continue
		}
		if !since.IsZero() && (now.Sub(since) >= time.Hour || (os.Getenv("DVA_QUEUE_AGED_IDLE") == "1" && idleEligible(*r, now))) {
			return 5 * time.Minute
		}
	}
	return short
}

// A light threshold is useful only if this snapshot has a light candidate.
// Preserve the ordinary light-first restart for mixed queues and old records
// whose class is not known until checkout.
func (d *drainer) recoveryClass(now time.Time, records []QueueRequestRecord) (heavy, found bool) {
	for _, rec := range records {
		if rec.State != RequestPending || d.excluded[rec.ID] || rec.timeoutRetryAt(now).After(now) || queueDebounceUntil(rec).After(now) {
			continue
		}
		if rec.EffectiveEstimate().Class != "heavy" {
			return false, true
		}
		found = true
	}
	return found, found
}

// A shared swap hold can stop selection before the per-candidate recovery
// path sees any work. Observe the same window and class that could run next.
// The samples and the next selection still have to pass the unchanged gates.
func (d *drainer) hostRecovery(now time.Time, host HostSample, records []QueueRequestRecord, mode string) (heavy, observe bool) {
	heavy, ready := d.recoveryClass(now, records)
	if !ready || (heavy && mode == modeFocus && !d.sched.focusAdmission(mode)) {
		return false, false
	}
	if host.Err == nil && host.SwapUsed >= d.sched.Load.MaxSwapUsedBytes {
		return heavy, pressureSupported() && host.pressureReason != nil
	}
	return heavy, d.canRecheckLoad(now, host, records) || heavy && d.observeHeavyWarning(now, host, records)
}

// This permits observation only. In particular, canRecheckLoad and the
// idle proof must still reject any warning. No lease is held while waiting.
func (d *drainer) observeHeavyWarning(now time.Time, host HostSample, records []QueueRequestRecord) bool {
	mode := d.sched.ModeAt(now)
	if !d.sched.asyncDrain || !pressureSupported() || (mode != modeLoad && !d.sched.focusAdmission(mode)) ||
		host.Err != nil || host.CPUs < 1 || host.SwapUsed < 0 || host.SwapUsed >= d.sched.Load.MaxSwapUsedBytes ||
		math.IsNaN(host.Load5) || math.IsInf(host.Load5, 0) || host.Load5 < 0 || host.pressureReason == nil {
		return false
	}
	heavy, ready := d.recoveryClass(now, records)
	if !ready || !heavy || host.pressureReason() != memoryWarning {
		return false
	}
	for i := range records {
		r := &records[i]
		if r.State == RequestPending && !d.excluded[r.ID] && r.EffectiveEstimate().Class == "heavy" &&
			r.Attempts == 0 && r.RetryQueuedAt.IsZero() && !r.RequestedAt.IsZero() &&
			now.Sub(r.RequestedAt) >= time.Hour && !queueDebounceUntil(*r).After(now) {
			return true
		}
	}
	return false
}

// Track ordinary and short light readiness separately. An earlier ordinary
// request must not hide a later CPU-exempt request.
func (d *drainer) nextLightReady(now time.Time, records []QueueRequestRecord, seen map[string]bool) (next, short time.Time) {
	for i := range records {
		r := &records[i]
		if r.State != RequestPending || d.excluded[r.ID] || seen[r.ID] || r.EffectiveEstimate().Class != "light" {
			continue
		}
		at := queueDebounceUntil(*r)
		if retry := r.timeoutRetryAt(now); retry.After(at) {
			at = retry
		}
		if !at.After(now) {
			at = now
		}
		if next.IsZero() || at.Before(next) {
			next = at
		}
		limits, err := estimateLimits(r.EffectiveEstimate())
		if err == nil && limits.shortLight && (short.IsZero() || at.Before(short)) {
			if _, err := d.sched.EffectiveLimit(limits); err == nil {
				short = at
			}
		}
	}
	return next, short
}

// Recheck a transient hold once per drain. No request, worktree or admission
// lease is held here.
// A successful observation restarts selection. An idle proof additionally
// requires fresh candidate samples and an idle-only lease.
func (d *drainer) recoverPressure(ctx context.Context, mode string, records []QueueRequestRecord, heavy bool) bool {
	period := max(5*time.Second, d.sched.WatchdogPeriod())
	now := queueNow()
	started := time.Now()
	base := d.recoveryBudget(mode, now, records)
	available := 2 * base
	if !d.opts.YieldAt.IsZero() {
		available = min(available, d.opts.YieldAt.Sub(now))
	}
	if min(base, available) < 2*period || d.sched.ModeAt(now) != mode || d.yieldDue() {
		return false
	}
	// Probe near the decision, not at the start of a five-minute wait.
	// Early recovery needs no iostat process. Both deadlines include its cost.
	parent := ctx
	end := started.Add(min(base, available))
	ctx, cancel := context.WithDeadline(parent, end)
	defer cancel()
	var probeAt <-chan time.Time
	if limit, ok := parent.Deadline(); ok {
		available = min(available, limit.Sub(started))
	}
	if base == 5*time.Minute && available > base {
		probeAt = time.After(time.Until(end.Add(-idleProbeTimeout - time.Second)))
	}
	ticks, stopTicks := recoveryTicks(period)
	defer stopTicks()
	var lightAt, shortAt time.Time
	var watch arrivalWatch
	// A short request can change the load decision even when the ordinary
	// thresholds coincide or we already observe ordinary light work.
	watchLight := mode == modeLoad && d.sched.asyncDrain ||
		heavy && ((mode == modeLoad && d.sched.Load.MaxLightLoad5PerCPU != nil) || d.sched.focusAdmission(mode))
	var seen map[string]bool
	if watchLight {
		seen = make(map[string]bool, len(records))
		for _, r := range records {
			// Only already-ready work had its turn. A deferred request can
			// become eligible before a later refresh of the store.
			seen[r.ID] = !queueDebounceUntil(r).After(now) && !r.timeoutRetryAt(now).After(now)
		}
		lightAt, shortAt = d.nextLightReady(now, records, seen)
	}
	idleCtx, stopIdle := context.WithDeadline(parent, started.Add(available))
	defer stopIdle()
	proof, observed, stopStream := beginIdleStream(d, idleCtx, mode, now, records)
	defer func() { stopStream() }()
	// Pressure can prevent the very first baseline too. Retry setup on a
	// fresh host sample under the same deadline and startIdle gates.
	retryIdle := observed == nil && d.idleTarget(records, now)
	var window idleWindow
	if observed != nil {
		d.doc.IdleObservation = "insufficient_idle"
	}
	var samples recoverySamples
	var warning warningWindow
	var calm calmWindow
	for {
		select {
		case <-ctx.Done():
			return false
		case point, ok := <-observed:
			if !ok {
				observed = nil
				d.doc.IdleObservation = "probe_unavailable"
				continue
			}
			if point.err != nil {
				d.doc.IdleObservation = "probe_error"
				d.doc.IdleObservationDetail = point.err.Error()
				observed = nil
				stopStream()
				continue
			}
			if point.percent >= 0 {
				d.doc.IdleSamples++
			}
			if !window.add(point) {
				continue
			}
			if ctx.Err() != nil || d.yieldDue() || d.sched.ModeAt(queueNow()) != mode {
				return false
			}
			if !proof.healthy(ctx, sampleHost()) || time.Since(point.at) > 5*time.Second || time.Now().UnixMilli()-point.at.UnixMilli() > 5000 {
				d.doc.IdleObservation = "stale_or_pressure"
				observed = nil
				stopStream()
				retryIdle = true
				continue
			}
			proof.until = queueNow().Add(30 * time.Second)
			proof.observationDeadline, _ = ctx.Deadline()
			d.idleReady = proof
			d.doc.IdleObservation = "qualified"
			return true
		case <-probeAt:
			probeAt = nil
			if ctx.Err() != nil || d.sched.ModeAt(queueNow()) != mode || d.yieldDue() {
				return false
			}
			budget := observationBudget(ctx, base, available, d.host.CPUs, resourceadmission.QueueCoreShare(), recoveryIdle)
			if budget > base && ctx.Err() == nil && time.Now().Before(end) {
				extended, stop := context.WithDeadline(parent, started.Add(budget))
				defer stop()
				ctx = extended
			}
		case <-ticks:
			now := queueNow()
			if d.sched.ModeAt(now) != mode || d.yieldDue() {
				return false
			}
			// New requests were absent from the initial pressure sample. A
			// ready light only changes the observation threshold. The outer
			// loop re-reads the queue and applies normal eligibility checks.
			if watchLight && d.paths.Store.Dir != "" && watch.due(d.paths.Store.Dir, time.Now()) {
				live, err := d.paths.Store.List(false)
				if err != nil {
					d.warnf("refresh light arrivals: %v", err)
					return false
				}
				lightAt, shortAt = d.nextLightReady(now, live, seen)
			}
			if !lightAt.IsZero() && !now.Before(lightAt) {
				heavy = false
			}
			shortLight := !shortAt.IsZero() && !now.Before(shortAt)
			host := sampleHost()
			if observed != nil && !proof.healthy(ctx, host) {
				stopStream()
				d.doc.IdleObservation = "pressure"
				observed = nil
				retryIdle = true
			} else if observed == nil && retryIdle {
				// Every retry starts a new process, baseline and proof. Require
				// enough time for the baseline plus a full 60-second window.
				deadline, ok := ctx.Deadline()
				if ok && time.Until(deadline) >= 65*time.Second {
					candidate := *d
					candidate.host = host
					proof, observed, stopStream = beginIdleStream(&candidate, idleCtx, mode, now, records)
					if observed != nil {
						window = idleWindow{}
						retryIdle = false
						d.doc.IdleObservation = "insufficient_idle"
					} else {
						stopStream()
					}
				}
			}
			if !heavy && warning.observe(ctx, d.sched, now, host) && ctx.Err() == nil {
				d.warning = &warning
				return true
			}
			// The recheck is spent once per drain. Keep observing while the
			// swap is calm but CPU or the window still refuses heavy work.
			if heavy && calm.observe(ctx, d.sched, now, host) && ctx.Err() == nil {
				host.stableSwap = true
				if d.sched.gate(now, true, 0, host, false).Start {
					d.calm = &calm
					return true
				}
				host.stableSwap = false
			}
			if samples.observeClass(d.sched, now, host, heavy, shortLight) {
				return ctx.Err() == nil
			}
		}
	}
}

// CPU recovery is only for an otherwise healthy host, with actual pending work.
func (d *drainer) canRecheckLoad(now time.Time, host HostSample, records []QueueRequestRecord) bool {
	mode := d.sched.ModeAt(now)
	if (mode != modeLoad && !d.sched.focusAdmission(mode)) || !pressureSupported() ||
		host.Err != nil || host.CPUs < 1 || host.SwapUsed < 0 ||
		host.SwapUsed >= d.sched.Load.MaxSwapUsedBytes ||
		host.pressureReason == nil || host.pressureReason() != "" ||
		math.IsNaN(host.Load5) || math.IsInf(host.Load5, 0) || host.Load5 < 0 ||
		host.Load5/float64(host.CPUs) < d.sched.Load.MaxLoad5PerCPU {
		return false
	}
	for _, rec := range records {
		if rec.State == RequestPending && !d.excluded[rec.ID] {
			return true
		}
	}
	return false
}

type recoverySamples struct {
	previous time.Time
	swap     int64
}

func (r *recoverySamples) observeClass(s *Schedule, now time.Time, h HostSample, heavy, shortLight bool) bool {
	if h.pressureReason == nil || h.SwapUsed < 0 ||
		math.IsNaN(h.Load5) || math.IsInf(h.Load5, 0) || h.Load5 < 0 ||
		!s.gate(now, heavy, 0, h, shortLight).Start || h.pressureReason() != "" {
		*r = recoverySamples{}
		return false
	}
	stable := !r.previous.IsZero() && now.Sub(r.previous) >= 5*time.Second && h.SwapUsed <= r.swap
	r.previous, r.swap = now, h.SwapUsed
	return stable
}
