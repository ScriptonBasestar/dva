package cirun

import (
	"context"
	"time"
)

// The places dva TASK-640 «창 경계» decides for the drain. TASK-639 fixes only
// when each one is called; the bodies here are pass-through defaults that
// TASK-640 replaces: the heavy pick condition, the exceeds_window refusal, the
// re-check after admission, the admission wait W and the watchdog before the
// first step.

// drainExceedsWindow reports whether a heavy job with these limits can never
// start before the next focus window («drain 한 번» 거르기 and 4.3). TASK-640
// defines it; until then no job exceeds the window.
func drainExceedsWindow(_ *Schedule, _ time.Time, _ bool, _ ProfileLimits) bool {
	return false
}

// drainPick is the pick condition of 4.3 at now: whether the candidate may
// start, and the reason it is held when it may not. Until TASK-640 it is the
// window gate with the effective limit, the decision the synchronous queue
// and `dva ci queue window` make.
func drainPick(s *Schedule, now time.Time, heavy bool, limits ProfileLimits, host HostSample) (bool, string, error) {
	limit, err := s.EffectiveLimit(limits)
	if err != nil {
		return false, "", err
	}
	d := s.Gate(now, heavy, limit, host)
	return d.Start, d.Reason, nil
}

// drainRecheck is the re-check after the lease is held and the claim recorded
// («입장»): false returns the request to pending with the reason. Until
// TASK-640 it accepts.
func drainRecheck(_ *Schedule, _ time.Time, _ bool, _ ProfileLimits) (bool, string) {
	return true, ""
}

// drainWaitLimit is W, the admission wait limit of one request («입장»).
// Until TASK-640 it is the profile's admission wait_timeout.
func drainWaitLimit(_ *Schedule, limits ProfileLimits) time.Duration {
	return limits.WaitTimeout
}

// drainWatchdog may cancel a run before its first step (TASK-640 «창 경계»).
// It returns the run context and a function that reports whether it fired; a
// run it ended before any step returns the request to pending as contended.
// Until TASK-640 it never fires.
func drainWatchdog(ctx context.Context, _ *Schedule, _ bool, _ ProfileLimits) (context.Context, func() bool) {
	return ctx, func() bool { return false }
}
