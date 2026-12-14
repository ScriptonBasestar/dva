package cirun

import (
	"context"
	"time"
)

// Recheck a transient hold once per drain, only after other eligible requests
// had their turns. No request, worktree or admission lease is held here.
// A successful observation only restarts selection; it never grants admission.
func (d *drainer) recoverPressure(ctx context.Context) bool {
	period := max(5*time.Second, d.sched.WatchdogPeriod())
	budget := min(time.Minute, d.sched.RetryPeriod())
	if budget < 2*period || d.sched.ModeAt(queueNow()) != modeOpen {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	tick := time.NewTicker(period)
	defer tick.Stop()
	var samples recoverySamples
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
			now := queueNow()
			if d.sched.ModeAt(now) != modeOpen {
				return false
			}
			if samples.observe(d.sched, now, sampleHost()) {
				return ctx.Err() == nil
			}
		}
	}
}

type recoverySamples struct {
	previous time.Time
	swap     int64
}

func (r *recoverySamples) observe(s *Schedule, now time.Time, h HostSample) bool {
	if h.pressureReason == nil || h.SwapUsed < 0 || !s.Gate(now, true, 0, h).Start || h.pressureReason() != "" {
		*r = recoverySamples{}
		return false
	}
	stable := !r.previous.IsZero() && now.Sub(r.previous) >= 5*time.Second && h.SwapUsed <= r.swap
	r.previous, r.swap = now, h.SwapUsed
	return stable
}
