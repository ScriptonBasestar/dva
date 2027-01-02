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

func calmSchedule() string {
	return strings.Replace(warningSchedule(), `"max_swap_used_bytes"`, `"allow_heavy_swap_recovery":true,"max_swap_used_bytes"`, 1)
}

func calmSample() HostSample {
	return HostSample{CPUs: 4, SwapUsed: 16 << 30, pressureReason: func() string { return "" }}
}

// The drain's first host check judges a light request. Without the light key it
// stops there, so a heavy key alone would never start anything.
func TestHeavySwapRecoveryNeedsLightRecovery(t *testing.T) {
	heavyOnly := strings.Replace(adrSchedule, `"max_swap_used_bytes"`, `"allow_heavy_swap_recovery":true,"max_swap_used_bytes"`, 1)
	for _, tc := range []struct {
		name, spec string
		valid      bool
	}{
		{"light key missing", heavyOnly, false},
		{"light key off", strings.Replace(heavyOnly, `"allow_heavy`, `"allow_light_pressure_recovery":false,"allow_heavy`, 1), false},
		{"light key on", strings.Replace(heavyOnly, `"allow_heavy`, `"allow_light_pressure_recovery":true,"allow_heavy`, 1), true},
		{"heavy key off", strings.Replace(heavyOnly, "true", "false", 1), true},
	} {
		if _, err := ReadSchedule(writeSchedule(t, tc.spec)); (err == nil) != tc.valid {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestHeavySwapRecoveryIsOptIn(t *testing.T) {
	now := kst(t, "03:00")
	stable, once := calmSample(), calmSample()
	stable.stableSwap = true
	warned := stable
	warned.pressureReason = func() string { return memoryWarning }
	on, off := mustSchedule(t, calmSchedule()), mustSchedule(t, warningSchedule())
	for _, tc := range []struct {
		name  string
		s     *Schedule
		host  HostSample
		start bool
	}{
		{"proved in a drain", on.ForAsyncDrain(), stable, true},
		{"one snapshot", on.ForAsyncDrain(), once, false},
		{"warning", on.ForAsyncDrain(), warned, false},
		{"synchronous run", on, stable, false},
		{"key off", off.ForAsyncDrain(), stable, false},
	} {
		if got := tc.s.Gate(now, true, 0, tc.host); got.Start != tc.start {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
	// The proof lifts the swap balance only. CPU and focus limits remain.
	stable.Load5 = 1
	if on.ForAsyncDrain().Gate(kst(t, "17:00"), true, 0, stable).Start {
		t.Error("CPU limit ignored")
	}
	stable.Load5 = 0
	if on.ForAsyncDrain().Gate(kst(t, "10:00"), true, 0, stable).Start {
		t.Error("focus window ignored")
	}
}

func TestCalmSwapNeedsAnUnchangedCounter(t *testing.T) {
	old := calmProbe
	t.Cleanup(func() { calmProbe = old })
	s := mustSchedule(t, calmSchedule()).ForAsyncDrain()
	for _, name := range []string{"steady", "long gap", "shrinking", "too soon", "writes", "reset", "unknown", "growth", "window", "clock back", "nan", "warning", "below ceiling", "no probe"} {
		t.Run(name, func(t *testing.T) {
			now := kst(t, "03:00")
			writes, ok := uint64(101), true
			calmProbe = func(context.Context, int64) (uint64, bool) { return writes, ok }
			h := calmSample()
			var w calmWindow
			if w.observe(t.Context(), s, now, h) || w.observe(t.Context(), s, now.Add(10*time.Second), h) {
				t.Fatal("premature recovery")
			}
			now = now.Add(20 * time.Second)
			want := false
			switch name {
			case "steady":
				want = true
			case "long gap":
				// The counter is cumulative, so it vouches for the whole gap.
				now, want = now.Add(10*time.Minute), true
			case "shrinking":
				h.SwapUsed--
				want = true
			case "too soon":
				now = now.Add(-time.Second)
			case "writes":
				writes++
			case "reset":
				writes--
			case "unknown":
				ok = false
			case "growth":
				h.SwapUsed++
			case "window":
				now = kst(t, "10:00")
			case "clock back":
				now = now.Add(-15 * time.Second)
			case "nan":
				h.Load5 = math.NaN()
			case "warning":
				h.pressureReason = func() string { return memoryWarning }
			case "below ceiling":
				h.SwapUsed = 8<<30 - 1
			case "no probe":
				h.pressureReason = nil
			}
			if got := w.observe(t.Context(), s, now, h); got != want {
				t.Fatalf("recovery %v, want %v", got, want)
			}
		})
	}
}

// The window restarts after a write instead of carrying older samples over.
func TestCalmSwapRestartsAfterAWrite(t *testing.T) {
	old := calmProbe
	t.Cleanup(func() { calmProbe = old })
	writes := uint64(1)
	calmProbe = func(context.Context, int64) (uint64, bool) { return writes, true }
	s := mustSchedule(t, calmSchedule()).ForAsyncDrain()
	now := kst(t, "03:00")
	var w calmWindow
	for i, want := range []bool{false, false, false, false, true} {
		if i == 2 {
			writes++
		}
		if got := w.observe(t.Context(), s, now.Add(time.Duration(i)*10*time.Second), calmSample()); got != want {
			t.Fatalf("sample %d: %v", i, got)
		}
	}
}

func TestDrainCalmSwapHeavyRevalidatesAtClaim(t *testing.T) {
	for _, name := range []string{"stable", "key off", "cpu", "writes during admission", "warning during admission"} {
		t.Run(name, func(t *testing.T) {
			d := newDrainFixtureWith(t, map[string]string{"dva.yml": intakeConfig})
			spec, start := calmSchedule(), "03:00"
			switch name {
			case "key off":
				spec = warningSchedule()
			case "cpu":
				// Light work passes its own CPU limit, so only heavy is held.
				start = "17:00"
				spec = strings.Replace(spec, `"max_load5_per_cpu": 0.25`, `"max_load5_per_cpu": 0.25, "max_light_load5_per_cpu": 0.6`, 1)
			}
			d.opts.SchedulePath = writeSchedule(t, spec)
			d.stubRun(t, "succeeded", false)
			now := kst(t, start)
			setNow := d.setClock(now)
			oldProbe, oldTicks := calmProbe, recoveryTicks
			t.Cleanup(func() { calmProbe, recoveryTicks = oldProbe, oldTicks })
			refused := name == "key off" || name == "cpu"
			var calls int
			var observing, admitted bool
			recoveryTicks = func(time.Duration) (<-chan time.Time, func()) {
				if observing {
					t.Fatal("second recovery attempt")
				}
				observing = true
				ticks := make(chan time.Time, 5)
				for range 5 {
					ticks <- now
				}
				return ticks, func() {}
			}
			sampleHost = func() HostSample {
				h := calmSample()
				if name == "cpu" {
					h.Load5 = 1.2
				}
				if observing && calls < 4 {
					calls++
					setNow(now.Add(time.Duration(calls) * 10 * time.Second))
					if refused && calls == 4 {
						// A new window ends the recovery without a real wait.
						setNow(now.Add(12 * time.Hour))
					}
				}
				if admitted && name == "warning during admission" {
					h.pressureReason = func() string { return memoryWarning }
				}
				return h
			}
			calmProbe = func(context.Context, int64) (uint64, bool) {
				if admitted && name == "writes during admission" {
					return 101, true
				}
				return 100, true
			}
			acquire := drainAcquire
			drainAcquire = func(ctx context.Context, dir string, p resourceadmission.Policy, digest, class, priority string, share resourceadmission.Share) (*resourceadmission.Lease, error) {
				if refused || calls < 3 || class != "heavy" {
					t.Fatalf("lease without proof: %s %d", class, calls)
				}
				admitted = true
				setNow(now.Add(5 * time.Minute))
				return acquire(ctx, dir, p, digest, class, priority, share)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			doc := d.drain(t, ctx)
			rec := d.record(t)
			if !observing || admitted == refused {
				t.Fatalf("observing %v admitted %v: %+v", observing, admitted, doc)
			}
			if name == "stable" {
				if d.runCalls != 1 || doc.SwapHeavyRequest != rec.ID || doc.WarningLightRequest != "" || rec.State != RequestPass {
					t.Fatalf("heavy did not run: %+v", doc)
				}
			} else if d.runCalls != 0 || rec.State != RequestPending || rec.Attempts != 0 || rec.LeaseClaim != "" || doc.SwapHeavyRequest != "" {
				t.Fatalf("heavy ran without current proof: %+v", doc)
			}
		})
	}
}
