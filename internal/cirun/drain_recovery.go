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

// A light request can leave debounce or retry backoff while we wait for
// heavy capacity. Ready work from the initial snapshot already had its
// turn. New arrivals can be eligible immediately. Selection revalidates.
func (d *drainer) nextLightReady(now time.Time, records []QueueRequestRecord, initial map[string]bool) time.Time {
	var next time.Time
	for i := range records {
		r := &records[i]
		if r.State != RequestPending || d.excluded[r.ID] || r.EffectiveEstimate().Class != "light" {
			continue
		}
		at := queueDebounceUntil(*r)
		if retry := r.timeoutRetryAt(now); retry.After(at) {
			at = retry
		}
		if !at.After(now) && !initial[r.ID] {
			return now
		}
		if at.After(now) && (next.IsZero() || at.Before(next)) {
			next = at
		}
	}
	return next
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
	var lightAt time.Time
	var watch arrivalWatch
	// In focus, ready light work has no CPU threshold.
	watchLight := heavy && ((mode == modeLoad && d.sched.Load.MaxLightLoad5PerCPU != nil) || d.sched.focusAdmission(mode))
	var seen map[string]bool
	if watchLight {
		seen = make(map[string]bool, len(records))
		for i := range records {
			seen[records[i].ID] = true
		}
		lightAt = d.nextLightReady(now, records, seen)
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
			if heavy && watchLight && (lightAt.IsZero() || now.Before(lightAt)) && d.paths.Store.Dir != "" && watch.due(d.paths.Store.Dir, time.Now()) {
				live, err := d.paths.Store.List(false)
				if err != nil {
					d.warnf("refresh light arrivals: %v", err)
					return false
				}
				lightAt = d.nextLightReady(now, live, seen)
			}
			if heavy && !lightAt.IsZero() && !now.Before(lightAt) {
				heavy = false
			}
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
			if samples.observeClass(d.sched, now, host, heavy) {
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

func (r *recoverySamples) observeClass(s *Schedule, now time.Time, h HostSample, heavy bool) bool {
	if h.pressureReason == nil || h.SwapUsed < 0 ||
		math.IsNaN(h.Load5) || math.IsInf(h.Load5, 0) || h.Load5 < 0 ||
		!s.Gate(now, heavy, 0, h).Start || h.pressureReason() != "" {
		*r = recoverySamples{}
		return false
	}
	stable := !r.previous.IsZero() && now.Sub(r.previous) >= 5*time.Second && h.SwapUsed <= r.swap
	r.previous, r.swap = now, h.SwapUsed
	return stable
}
