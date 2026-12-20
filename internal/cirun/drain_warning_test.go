//go:build darwin || linux

package cirun

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func warningSchedule() string {
	return strings.Replace(adrSchedule, `"max_swap_used_bytes"`, `"allow_light_pressure_recovery":true,"max_warning_light_swap_bytes":19327352832,"max_swap_used_bytes"`, 1)
}

func TestWarningScheduleOptIn(t *testing.T) {
	for _, spec := range []string{
		strings.Replace(warningSchedule(), "19327352832", "8589934592", 1),
		strings.Replace(warningSchedule(), "19327352832", "null", 1),
		strings.Replace(warningSchedule(), "19327352832", "0", 1),
		strings.Replace(warningSchedule(), "true", "false", 1),
	} {
		if _, err := ReadSchedule(writeSchedule(t, spec)); err == nil {
			t.Errorf("accepted %s", spec)
		}
	}
	h := warningSample()
	h.stableWarning = true
	s := mustSchedule(t, warningSchedule())
	now := kst(t, "03:00")
	if s.Gate(now, false, 0, h).Start || s.ForAsyncDrain().Gate(now, true, 0, h).Start || !s.ForAsyncDrain().Gate(now, false, 0, h).Start {
		t.Fatal("only opted-in async light can use the observation")
	}
	h.stableWarning = false
	if s.ForAsyncDrain().Gate(now, false, 0, h).Start {
		t.Fatal("one snapshot is insufficient")
	}
}

func warningSample() HostSample {
	return HostSample{CPUs: 4, SwapUsed: 16 << 30, pressureReason: func() string { return memoryWarning }}
}

func TestWarningSamplesNeedContinuousEvidence(t *testing.T) {
	old := warningProbe
	t.Cleanup(func() { warningProbe = old })
	s := mustSchedule(t, warningSchedule()).ForAsyncDrain()
	for _, name := range []string{"steady", "too soon", "writes", "reset", "unknown", "growth", "gap", "window", "cpu", "nan", "critical", "ceiling", "no probe"} {
		t.Run(name, func(t *testing.T) {
			now := kst(t, "03:00")
			writes, ok := uint64(101), true
			warningProbe = func(context.Context, int64) (uint64, bool) { return writes, ok }
			h := warningSample()
			var w warningWindow
			if w.observe(t.Context(), s, now, h) || w.observe(t.Context(), s, now.Add(10*time.Second), h) {
				t.Fatal("premature recovery")
			}
			now = now.Add(20 * time.Second)
			switch name {
			case "too soon":
				now = now.Add(-time.Second)
			case "writes":
				writes++
				h.SwapUsed--
			case "reset":
				writes--
			case "unknown":
				ok = false
			case "growth":
				h.SwapUsed++
			case "gap":
				now = now.Add(time.Minute)
			case "window":
				now = kst(t, "10:00")
			case "cpu":
				h.Load5 = 1
			case "nan":
				h.Load5 = math.NaN()
			case "critical":
				h.pressureReason = func() string { return "critical memory pressure" }
			case "ceiling":
				h.SwapUsed = 18 << 30
			case "no probe":
				h.pressureReason = nil
			}
			if w.observe(t.Context(), s, now, h) != (name == "steady") {
				t.Fatal("unexpected recovery")
			}
		})
	}
}

func TestWarningCounterInput(t *testing.T) {
	if value, ok := parseSwapouts("Swapins:  123.\nSwapouts:      1234567.\n"); !ok || value != 1234567 {
		t.Fatal("counter missing")
	}
	for _, s := range []string{"", "Swapouts: -5.", "Swapouts: 5", "Swapouts: 5.\nSwapouts: 5."} {
		if _, ok := parseSwapouts(s); ok {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestDrainWarningLightRevalidatesAtClaim(t *testing.T) {
	for _, name := range []string{"stable", "writes during admission", "critical during admission"} {
		t.Run(name, func(t *testing.T) {
			spec := strings.Replace(intakeConfig, "class: heavy", "class: light", 1)
			d := newDrainFixtureWith(t, map[string]string{"dva.yml": spec})
			d.opts.SchedulePath = writeSchedule(t, warningSchedule())
			d.stubRun(t, "succeeded", false)
			now := kst(t, "03:00")
			setNow := d.setClock(now)
			oldProbe, oldTicks := warningProbe, recoveryTicks
			t.Cleanup(func() { warningProbe, recoveryTicks = oldProbe, oldTicks })
			var calls int
			var observing, admitted bool
			recoveryTicks = func(time.Duration) (<-chan time.Time, func()) {
				if observing {
					t.Fatal("second recovery attempt")
				}
				observing = true
				ticks := make(chan time.Time, 3)
				for range 3 {
					ticks <- now
				}
				return ticks, func() {}
			}
			sampleHost = func() HostSample {
				h := warningSample()
				if observing && calls < 3 {
					calls++
					setNow(now.Add(time.Duration(calls) * 10 * time.Second))
				}
				if admitted && name == "critical during admission" {
					h.pressureReason = func() string { return "critical memory pressure" }
				}
				return h
			}
			warningProbe = func(context.Context, int64) (uint64, bool) {
				if admitted && name == "writes during admission" {
					return 101, true
				}
				return 100, true
			}
			acquire := drainAcquire
			drainAcquire = func(ctx context.Context, dir string, p resourceadmission.Policy, digest, class, priority string, share resourceadmission.Share) (*resourceadmission.Lease, error) {
				if calls != 3 || !share.RequireIdle || class != "light" {
					t.Fatalf("unrestricted lease: %v %d", share, calls)
				}
				admitted = true
				return acquire(ctx, dir, p, digest, class, priority, share)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			doc := d.drain(t, ctx)
			rec := d.record(t)
			if !admitted {
				t.Fatalf("did not reach admission: %+v", doc)
			}
			if name == "stable" {
				if d.runCalls != 1 || d.runs[0].HeldLease.WorkerCap != 1 || !d.runs[0].HeldLease.limitedLight || doc.WarningLightRequest != rec.ID || rec.State != RequestPass {
					t.Fatalf("limited run: %+v", doc)
				}
			} else if d.runCalls != 0 || rec.State != RequestPending || rec.Attempts != 0 || rec.LeaseClaim != "" || doc.WarningLightRequest != "" {
				t.Fatalf("stale evidence allowed run: %+v", doc)
			}
		})
	}
}
