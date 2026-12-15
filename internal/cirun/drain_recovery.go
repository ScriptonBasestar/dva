package cirun

import (
	"context"
	"math"
	"time"
)

var recoveryTicks = func(period time.Duration) (<-chan time.Time, func()) {
	ticker := time.NewTicker(period)
	return ticker.C, ticker.Stop
}

// Recheck a transient hold once per drain. No request, worktree or admission
// lease is held here.
// A successful observation only restarts selection; it never grants admission.
func (d *drainer) recoverPressure(ctx context.Context, mode string) bool {
	period := max(5*time.Second, d.sched.WatchdogPeriod())
	budget := min(time.Minute, d.sched.RetryPeriod())
	now := queueNow()
	if !d.opts.YieldAt.IsZero() {
		budget = min(budget, d.opts.YieldAt.Sub(now))
	}
	if budget < 2*period || d.sched.ModeAt(now) != mode || d.yieldDue() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	ticks, stopTicks := recoveryTicks(period)
	defer stopTicks()
	var samples recoverySamples
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticks:
			now := queueNow()
			if d.sched.ModeAt(now) != mode || d.yieldDue() {
				return false
			}
			if samples.observe(d.sched, now, sampleHost()) {
				return ctx.Err() == nil
			}
		}
	}
}

// CPU recovery is only for an otherwise healthy host, with actual pending work.
func (d *drainer) canRecheckLoad(now time.Time, host HostSample, records []QueueRequestRecord) bool {
	if d.sched.ModeAt(now) != modeLoad || !pressureSupported() ||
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

func (r *recoverySamples) observe(s *Schedule, now time.Time, h HostSample) bool {
	if h.pressureReason == nil || h.SwapUsed < 0 ||
		math.IsNaN(h.Load5) || math.IsInf(h.Load5, 0) || h.Load5 < 0 ||
		!s.Gate(now, true, 0, h).Start || h.pressureReason() != "" {
		*r = recoverySamples{}
		return false
	}
	stable := !r.previous.IsZero() && now.Sub(r.previous) >= 5*time.Second && h.SwapUsed <= r.swap
	r.previous, r.swap = now, h.SwapUsed
	return stable
}
