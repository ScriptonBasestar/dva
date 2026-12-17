package cirun

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// The window boundary of the drain (dva TASK-640 «창 경계», ADR-0013 §1, §2,
// §5). Every window decision goes through Schedule.Gate and NextFocusStart;
// L is Schedule.EffectiveLimit (wait_timeout + execution limit + grace) and R
// is L − wait_timeout, the execution limit + grace a run still needs once it
// holds its lease. B, the next focus start, is used for heavy work only, and
// it is the one place a heavy run is cut.

// drainHorizon is how far ahead exceeds_window looks for a start: the
// minimum horizon of the synchronous path (queue.go), so a request that can
// never start is refused instead of waiting forever.
const drainHorizon = 7 * 24 * time.Hour

// errWindowBoundary is the cause the watchdog cancels a heavy run with.
var errWindowBoundary = errors.New("the heavy run reached the next focus window")

// drainBounds returns L and R for limits. EffectiveLimit refuses a missing
// limit and an overflow.
func drainBounds(s *Schedule, limits ProfileLimits) (l, r time.Duration, err error) {
	l, err = s.EffectiveLimit(limits)
	if err != nil {
		return 0, 0, err
	}
	return l, l - limits.WaitTimeout, nil
}

// drainExceedsWindow reports whether a heavy job with these limits can never
// start before the next focus window in the next seven days: max(L, min_wait
// + R) is longer than LongestHeavyRoom(now, now + 7d). A job that is not
// heavy, or whose resolved execution limit is 0, never exceeds the window;
// limits EffectiveLimit refuses are left to the pick, which reports them.
func drainExceedsWindow(s *Schedule, now time.Time, heavy bool, limits ProfileLimits) bool {
	if !heavy || limits.Timeout <= 0 || (s.asyncDrain && s.FocusHeavyWorkers > 0) {
		return false
	}
	l, r, err := drainBounds(s, limits)
	if err != nil {
		return false
	}
	need, ok := addDurations(s.MinWaitPeriod(), r)
	if !ok {
		return true
	}
	return max(l, need) > s.LongestHeavyRoom(now, now.Add(drainHorizon))
}

// drainDecision is the pick of «drain 한 번» 4.3 at one instant, and what
// admission needs from it.
type drainDecision struct {
	preclaimHold string
	Start        bool
	// Mode is the window at At, from Gate.
	Mode string
	// Reason is the attempt line's reason when Start is false; Detail is
	// its detail.
	Reason, Detail string
	At             time.Time
	// Wait is W, the admission wait limit; Deadline is At + W.
	Wait     time.Duration
	Deadline time.Time
	// Remaining is R.
	Remaining time.Duration
}

// drainPick is the pick condition of 4.3 at now. Gate with L must start
// (a heavy job therefore ends within now + L ≤ B), and a heavy job must also
// fit now + W + R ≤ B, which Gate alone does not ensure when min_wait is
// longer than wait_timeout; otherwise the reason is window_boundary.
func drainPick(s *Schedule, now time.Time, heavy bool, limits ProfileLimits, host HostSample) (drainDecision, error) {
	l, r, err := drainBounds(s, limits)
	if err != nil {
		return drainDecision{}, err
	}
	g := s.Gate(now, heavy, l, host)
	d := drainDecision{Start: g.Start, Mode: g.Mode, Reason: g.Reason, At: now, Remaining: r, preclaimHold: g.preclaimHold}
	if !g.Start {
		return d, nil
	}
	d.Wait = drainWaitLimit(s, now, g.Mode, heavy, limits, r)
	if heavy && !(s.asyncDrain && s.FocusHeavyWorkers > 0 && g.Mode == modeFocus) {
		b := s.NextFocusStart(now)
		need, ok := addDurations(d.Wait, r)
		if !ok || now.Add(need).After(b) {
			d.Start, d.Reason, d.Wait = false, ReasonWindowBoundary, 0
			d.preclaimHold = holdFocusBoundary
			d.Detail = fmt.Sprintf("now + admission wait %s + run limit %s reaches the focus window at %s", max(limits.WaitTimeout, s.MinWaitPeriod()), r, b.In(s.location).Format("2006-01-02 15:04 MST"))
			return d, nil
		}
	}
	d.Deadline = now.Add(d.Wait)
	return d, nil
}

// drainWaitLimit is W at now in window mode: max(wait_timeout, min_wait),
// and for a heavy job in an open window also B − now − R, so the one
// admission wait there ends exactly when the run must start to finish by B.
// B is a heavy job's bound only, so a job that is not heavy waits
// max(wait_timeout, min_wait) in every window.
func drainWaitLimit(s *Schedule, now time.Time, mode string, heavy bool, limits ProfileLimits, r time.Duration) time.Duration {
	w := max(limits.WaitTimeout, s.MinWaitPeriod())
	if heavy && mode == modeOpen {
		w = max(w, s.NextFocusStart(now).Sub(now)-r)
	}
	return w
}

// drainRefusal is Gate with limit at now as a drain stop: "" when it starts,
// else contended for a window refusal (a heavy job in a focus window, or one
// whose limit reaches B) and load_high for a host refusal (swap, load in a
// load window, an unreadable sample), with Gate's reason. Gate checks the
// window before the host, so the window decides when both refuse.
func drainRefusal(s *Schedule, now time.Time, heavy bool, limit time.Duration, host HostSample) (state, reason string) {
	g := s.Gate(now, heavy, limit, host)
	if g.Start {
		return "", ""
	}
	// A sample with no load and no swap passes every host check, so Gate
	// refusing it is the window's refusal.
	if !s.Gate(now, heavy, limit, drainCalmHost).Start {
		return DrainContended, g.Reason
	}
	return DrainLoadHigh, g.Reason
}

// drainCalmHost is a host sample every host check of Gate accepts.
var drainCalmHost = HostSample{CPUs: 1}

// drainRecheck is the re-check right after the lease is held and the claim
// recorded («입장»): Gate with R, since admission is over and the run starts
// now. A refusal returns the request to pending and stops the drain with the
// state drainRefusal names.
func drainRecheck(s *Schedule, now time.Time, heavy bool, r time.Duration, host HostSample) (state, reason string) {
	return drainRefusal(s, now, heavy, r, host)
}

// drainWatch is one run's watchdog. stop ends it before the result is read;
// fired then says whether it cut the run at B and the window it read then.
type drainWatch struct {
	mu      sync.Mutex
	fired   bool
	mode    string
	stopped bool
	stop    func()
}

func (w *drainWatch) result() (bool, string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fired, w.mode
}

// drainWatchdog watches a heavy run: every watchdog_interval it reads the
// wall clock, and once that is at or past B, taken when the run starts, it
// cancels the run with errWindowBoundary and keeps ModeAt(wall) for the
// attempt line. It reads the wall clock because Go timers run on the
// monotonic clock, which can stop while macOS sleeps; it does not use
// DVA_DEADLINE, whose result is timed_out. A run that is not heavy also runs
// in a focus window, so it is never cut; its profile limit bounds it.
func drainWatchdog(ctx context.Context, s *Schedule, heavy bool) (context.Context, *drainWatch) {
	w := &drainWatch{stop: func() {}}
	if !heavy {
		return ctx, w
	}
	boundary := s.NextFocusStart(queueNow())
	runCtx, cancel := context.WithCancelCause(ctx)
	done, exited := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.stop = func() {
		once.Do(func() {
			w.mu.Lock()
			w.stopped = true
			w.mu.Unlock()
			close(done)
			<-exited
			cancel(nil)
		})
	}
	go func() {
		defer close(exited)
		ticker := time.NewTicker(s.WatchdogPeriod())
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-runCtx.Done():
				return
			case <-ticker.C:
			}
			// Round(0) drops the monotonic reading: the comparison is the
			// wall clock against the wall-clock boundary.
			wall := queueNow().Round(0)
			if wall.Before(boundary) {
				continue
			}
			w.mu.Lock()
			if w.stopped {
				w.mu.Unlock()
				return
			}
			w.fired, w.mode = true, s.ModeAt(wall)
			w.mu.Unlock()
			cancel(errWindowBoundary)
			return
		}
	}()
	return runCtx, w
}
