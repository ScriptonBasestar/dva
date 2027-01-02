//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func (r *recoverySamples) observe(s *Schedule, now time.Time, h HostSample) bool {
	return r.observeClass(s, now, h, true, false)
}

func TestHeavyRecoveryRequiresStableLiveSamples(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	start := kst(t, "03:00")
	ok := func() string { return "" }
	host := HostSample{CPUs: 4, SwapUsed: 20, pressureReason: ok}
	for name, bad := range map[string]HostSample{
		"missing":    {CPUs: 4},
		"unreadable": {Err: errors.New("sample"), pressureReason: ok},
		"pressure":   {CPUs: 4, pressureReason: func() string { return memoryWarning }},
		"ceiling":    {CPUs: 4, SwapUsed: s.Load.MaxSwapUsedBytes, pressureReason: ok},
	} {
		var r recoverySamples
		if r.observe(s, start, host) || r.observe(s, start.Add(5*time.Second), bad) || r.observe(s, start.Add(10*time.Second), host) || !r.observe(s, start.Add(15*time.Second), host) {
			t.Fatalf("%s: missing fresh consecutive samples", name)
		}
	}
	var r recoverySamples
	r.observe(s, start, host)
	host.SwapUsed++
	if r.observe(s, start.Add(10*time.Second), host) || r.observe(s, start.Add(11*time.Second), host) || r.observe(s, kst(t, "10:00"), host) {
		t.Fatal("growth, short interval or focus window allowed")
	}
	host.pressureReason = func() string { return memoryWarning }
	if s.Gate(start, true, time.Minute, host).Start || !s.Gate(start, false, time.Minute, host).Start {
		t.Fatal("live pressure must hold heavy work without blocking light below the ceiling")
	}
}

func TestLoadRecoveryEligibility(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	d := drainer{sched: s, excluded: map[string]bool{"excluded": true}}
	now := kst(t, "16:30")
	host := HostSample{CPUs: 4, Load5: 2, SwapUsed: 20, pressureReason: func() string { return "" }}
	pending := []QueueRequestRecord{{ID: "request", State: RequestPending}}
	if !d.canRecheckLoad(now, host, pending) {
		t.Fatal("healthy host with high CPU load and pending work should be rechecked")
	}
	badHosts := map[string]HostSample{
		"error":    {Err: errors.New("sample"), CPUs: 4, Load5: 2, pressureReason: host.pressureReason},
		"cpu":      {CPUs: 0, Load5: 2, pressureReason: host.pressureReason},
		"swap":     {CPUs: 4, Load5: 2, SwapUsed: s.Load.MaxSwapUsedBytes, pressureReason: host.pressureReason},
		"pressure": {CPUs: 4, Load5: 2, pressureReason: func() string { return memoryWarning }},
		"no probe": {CPUs: 4, Load5: 2},
		"nan":      {CPUs: 4, Load5: math.NaN(), pressureReason: host.pressureReason},
		"infinite": {CPUs: 4, Load5: math.Inf(1), pressureReason: host.pressureReason},
		"negative": {CPUs: 4, Load5: -1, pressureReason: host.pressureReason},
		"healthy":  {CPUs: 4, Load5: 0, pressureReason: host.pressureReason},
	}
	for name, bad := range badHosts {
		if d.canRecheckLoad(now, bad, pending) {
			t.Errorf("%s host was eligible", name)
		}
	}
	if d.canRecheckLoad(now, host, nil) ||
		d.canRecheckLoad(now, host, []QueueRequestRecord{{ID: "excluded", State: RequestPending}}) ||
		d.canRecheckLoad(now, host, []QueueRequestRecord{{ID: "done", State: RequestPass}}) ||
		d.canRecheckLoad(kst(t, "03:00"), host, pending) {
		t.Fatal("empty, excluded, finished, or wrong-window work was eligible")
	}
}

func TestFocusCPURecheckRequiresAsyncOptIn(t *testing.T) {
	now := kst(t, "10:00")
	s := mustSchedule(t, adrSchedule)
	s.FocusHeavyWorkers = 2
	d := drainer{sched: s, host: HostSample{CPUs: 4, Load5: 3, pressureReason: func() string { return "" }}}
	rows := []QueueRequestRecord{{State: RequestPending, RequestedAt: now.Add(-time.Hour)}}
	if d.canRecheckLoad(now, d.host, rows) {
		t.Fatal("synchronous focus must stay closed")
	}
	d.sched = s.ForAsyncDrain()
	if got := d.recoveryBudget(modeFocus, now, rows); got != 5*time.Minute {
		t.Fatalf("aged CPU hold got %v", got)
	}
	d.host.SwapUsed = s.Load.MaxSwapUsedBytes
	if got := d.recoveryBudget(modeFocus, now, rows); got != time.Minute {
		t.Fatalf("swap hold got %v", got)
	}
}

func TestLoadRecoveryRequiresStableSamples(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	now := kst(t, "16:30")
	host := HostSample{CPUs: 4, Load5: 0.2, SwapUsed: 20, pressureReason: func() string { return "" }}
	var samples recoverySamples
	if samples.observe(s, now, host) || !samples.observe(s, now.Add(5*time.Second), host) {
		t.Fatal("two stable samples should be required")
	}
	host.Load5 = math.NaN()
	if samples.observe(s, now.Add(10*time.Second), host) {
		t.Fatal("invalid load must reset samples")
	}
	host.Load5 = 0.2
	if samples.observe(s, now.Add(15*time.Second), host) {
		t.Fatal("recovery must reestablish two fresh samples")
	}
}

func TestDrainRecoveryCancelled(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	d := drainer{sched: s}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if d.recoverPressure(ctx, modeOpen, nil, true) {
		t.Fatal("cancelled recovery restarted selection")
	}
}

func TestIdleObservationRestartsAfterPressure(t *testing.T) {
	for _, tc := range []struct {
		name       string
		onset      time.Duration
		persistent bool
		wantStarts int
	}{
		{"midstream clears", 10 * time.Second, false, 2},
		{"midstream persists", 10 * time.Second, true, 1},
		{"initial clears", 0, false, 1},
		{"initial persists", 0, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start, wall := time.Now(), kst(t, "16:30")
				oldNow, oldSample, oldStart, oldCounters := queueNow, sampleHost, beginIdle, idleReadCounters
				defer func() { queueNow, sampleHost, beginIdle, idleReadCounters = oldNow, oldSample, oldStart, oldCounters }()
				queueNow = func() time.Time { return wall.Add(time.Since(start)) }
				host := func() HostSample {
					reason := ""
					if time.Since(start) >= tc.onset && (tc.persistent || time.Since(start) < 20*time.Second) {
						reason = memoryWarning
					}
					return HostSample{CPUs: 8, Load5: 20, SwapUsed: 20, pressureReason: func() string { return reason }}
				}
				sampleHost = host
				idleReadCounters = func(context.Context, int64) (uint64, bool) { return 7, true }
				starts := 0
				beginIdle = func(_ *drainer, ctx context.Context, mode string, _ time.Time, _ []QueueRequestRecord) (*idleProof, <-chan idlePoint) {
					if sampleHost().pressureReason() != "" {
						return nil, nil
					}
					starts++
					points := make(chan idlePoint)
					go func() {
						defer close(points)
						for n := 0; ; n++ {
							value := 60
							if n == 0 {
								value = -1
							}
							select {
							case points <- idlePoint{at: time.Now(), percent: value}:
							case <-ctx.Done():
								return
							}
							select {
							case <-time.After(5 * time.Second):
							case <-ctx.Done():
								return
							}
						}
					}()
					return &idleProof{mode: mode, swap: 20, writes: 7}, points
				}
				d := drainer{sched: mustSchedule(t, adrSchedule), host: host()}
				records := []QueueRequestRecord{{State: RequestPending, RequestedAt: wall.Add(-2 * time.Hour), QueueIntent: QueueIntent{QueuePurpose: "user"}, Estimate: RequestEstimate{Class: "heavy", Timeout: "1m", WaitTimeout: "1m"}}}
				got := d.recoverPressure(t.Context(), modeLoad, records, true)
				if tc.persistent {
					if got || starts != tc.wantStarts {
						t.Fatalf("persistent pressure: got=%t starts=%d", got, starts)
					}
				} else if !got || starts != tc.wantStarts || time.Since(start) < 80*time.Second || d.doc.IdleObservation != "qualified" {
					t.Fatalf("missing fresh retry: got=%t starts=%d elapsed=%v observation=%s", got, starts, time.Since(start), d.doc.IdleObservation)
				}
			})
		})
	}
}

func TestDrainPressureRecoveryWindows(t *testing.T) {
	for _, tc := range []struct {
		at           string
		focusWorkers bool
		wantRun      bool
		cpuHold      bool
	}{
		{"03:00", false, true, false},
		{"16:30", false, true, false},
		{"10:00", true, true, false},
		{"10:00", false, false, false},
		{"10:00", true, true, true},
		{"10:00", false, false, true},
	} {
		t.Run(tc.at, func(t *testing.T) {
			d := newDrainFixture(t)
			if tc.focusWorkers {
				d.opts.SchedulePath = writeSchedule(t, strings.Replace(adrSchedule, `"version": 1`, `"version": 1, "focus_heavy_workers": 2`, 1))
			}
			d.stubRun(t, "succeeded", false)
			now := kst(t, tc.at)
			setNow := d.setClock(now)
			oldTicks := recoveryTicks
			t.Cleanup(func() { recoveryTicks = oldTicks })
			var observing bool
			recoveryTicks = func(time.Duration) (<-chan time.Time, func()) {
				if observing || !tc.wantRun {
					t.Fatal("unexpected recovery wait")
				}
				observing = true
				ticks := make(chan time.Time, 2)
				ticks <- now
				ticks <- now
				return ticks, func() {}
			}
			var samples atomic.Int32
			sampleHost = func() HostSample {
				if tc.cpuHold && !observing {
					return HostSample{CPUs: 4, Load5: 3, SwapUsed: 20, pressureReason: func() string { return "" }}
				}
				reason := memoryWarning
				if observing {
					reason = ""
					setNow(now.Add(time.Duration(samples.Add(1)) * 10 * time.Second))
				}
				return HostSample{CPUs: 4, SwapUsed: 20, pressureReason: func() string { return reason }}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			doc := d.drain(t, ctx)
			rec := d.record(t)
			if !tc.wantRun {
				if rec.State != RequestPending || rec.Attempts != 0 || d.runCalls != 0 {
					t.Fatalf("disabled focus window: %+v", doc)
				}
				return
			}
			if !observing || samples.Load() < 3 || d.runCalls != 1 || rec.State != RequestPass || rec.Attempts != 1 {
				t.Fatalf("missing re-selection after recovery: samples=%d record=%+v doc=%+v", samples.Load(), rec, doc)
			}
			if tc.focusWorkers && d.runs[0].HeldLease.WorkerCap != 2 {
				t.Fatal("focus worker limit lost on recovery")
			}
		})
	}
}

func TestDrainLoadRecoveryRestartsSelection(t *testing.T) {
	for _, initial := range []float64{3, 2} {
		d := newDrainFixture(t)
		d.opts.SchedulePath = writeSchedule(t, strings.Replace(adrSchedule, `"max_load5_per_cpu": 0.25`, `"max_load5_per_cpu": 0.25, "max_light_load5_per_cpu": 0.6`, 1))
		d.stubRun(t, "succeeded", false)
		now := kst(t, "16:30")
		setNow := d.setClock(now)
		oldTicks := recoveryTicks
		t.Cleanup(func() { recoveryTicks = oldTicks })
		recoveryTicks = func(time.Duration) (<-chan time.Time, func()) {
			ticks := make(chan time.Time, 4)
			for range 4 {
				ticks <- now
			}
			return ticks, func() {}
		}
		var calls atomic.Int32
		sampleHost = func() HostSample {
			count := calls.Add(1)
			setNow(now.Add(time.Duration(count) * 5 * time.Second))
			// Two light-only samples must not exhaust the single recovery
			// observation before two genuinely heavy-ready ones arrive.
			load := 0.0
			switch count {
			case 1:
				load = initial
			case 2, 3:
				load = 2
			}
			return HostSample{CPUs: 4, Load5: load, SwapUsed: 20, pressureReason: func() string { return "" }}
		}
		doc := d.drain(t, context.Background())
		if d.runCalls != 1 || d.record(t).State != RequestPass || doc.ExitCode != 0 {
			t.Fatalf("load %v: calls=%d record=%+v document=%+v", initial, d.runCalls, d.record(t), doc)
		}
	}
}

func TestRecoveryClassFollowsReadyRequests(t *testing.T) {
	now := kst(t, "16:30")
	d := drainer{excluded: map[string]bool{"skip": true}}
	heavy := QueueRequestRecord{State: RequestPending, Estimate: RequestEstimate{Class: "heavy"}}
	light := QueueRequestRecord{State: RequestPending, Estimate: RequestEstimate{Class: "light"}}
	if _, ready := d.recoveryClass(now, nil); ready {
		t.Fatal("empty queue has no recovery target")
	}
	if onlyHeavy, ready := d.recoveryClass(now, []QueueRequestRecord{heavy, light}); onlyHeavy || !ready {
		t.Fatal("mixed queue should observe light recovery")
	}
	light.ID = "skip"
	if onlyHeavy, ready := d.recoveryClass(now, []QueueRequestRecord{heavy, light}); !onlyHeavy || !ready {
		t.Fatal("excluded light work must not shorten heavy recovery")
	}
}

func TestHeavyRecoveryNoticesLightEligibility(t *testing.T) {
	for _, kind := range []string{"debounce", "backoff", "excluded", "already-ready"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start, window := time.Now(), kst(t, "16:30")
				oldNow, oldHost := queueNow, sampleHost
				defer func() { queueNow, sampleHost = oldNow, oldHost }()
				queueNow = func() time.Time { return window.Add(time.Since(start)) }
				sampleHost = func() HostSample {
					return HostSample{CPUs: 4, Load5: 2, pressureReason: func() string { return "" }}
				}
				d := drainer{sched: mustSchedule(t, adrSchedule), excluded: map[string]bool{"excluded": true}}
				limit := 0.6
				d.sched.Load.MaxLightLoad5PerCPU = &limit
				light := QueueRequestRecord{ID: kind, State: RequestPending, RequestedAt: window,
					Estimate: RequestEstimate{Class: "light", Timeout: "40s"}, QueueDebounce: 20 * time.Second}
				switch kind {
				case "backoff":
					light.Reason, light.Attempts, light.RetryQueuedAt = "timed_out", 1, window
				case "already-ready":
					light.QueueDebounce = 0
				}
				records := []QueueRequestRecord{{State: RequestPending, Estimate: RequestEstimate{Class: "heavy"}}, light}
				ok := d.recoverPressure(t.Context(), modeLoad, records, true)
				want := kind == "debounce" || kind == "backoff"
				if ok != want || ok && time.Since(start) != 30*time.Second {
					t.Fatalf("restart=%t after %v", ok, time.Since(start))
				}
			})
		})
	}
}

func TestShortLightRecoveryUnderHighLoad(t *testing.T) {
	for _, kind := range []string{"debounce", "backoff", "excluded", "already-ready"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start, window := time.Now(), kst(t, "16:30")
				oldNow, oldHost := queueNow, sampleHost
				defer func() { queueNow, sampleHost = oldNow, oldHost }()
				queueNow = func() time.Time { return window.Add(time.Since(start)) }
				sampleHost = func() HostSample {
					return HostSample{CPUs: 4, Load5: 4, pressureReason: func() string { return "" }}
				}
				d := drainer{sched: mustSchedule(t, adrSchedule).ForAsyncDrain(), excluded: map[string]bool{"excluded": true}}
				light := QueueRequestRecord{ID: kind, State: RequestPending, RequestedAt: window,
					Estimate: RequestEstimate{Class: "light", Timeout: "10s", WaitTimeout: "1m"}, QueueDebounce: 20 * time.Second}
				want := 30 * time.Second
				switch kind {
				case "backoff":
					light.Reason, light.Attempts, light.RetryQueuedAt = "timed_out", 1, window
					want = 20 * time.Second
				case "already-ready":
					light.QueueDebounce = 0
				}
				ordinary := QueueRequestRecord{ID: "ordinary", State: RequestPending, Estimate: RequestEstimate{Class: "light", Timeout: "1m", WaitTimeout: "1m"}}
				ok := d.recoverPressure(t.Context(), modeLoad, []QueueRequestRecord{ordinary, light}, false)
				if ok != (kind == "debounce" || kind == "backoff") || ok && time.Since(start) != want {
					t.Fatalf("restart=%t after %v", ok, time.Since(start))
				}
			})
		})
	}
}

func TestDrainLoadRecoveryStopsOnCancellation(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	now := kst(t, "16:30")
	queueNow = func() time.Time { return now }
	oldTicks := recoveryTicks
	t.Cleanup(func() { recoveryTicks = oldTicks })
	recoveryTicks = func(time.Duration) (<-chan time.Time, func()) {
		ticks := make(chan time.Time, 1)
		ticks <- now
		return ticks, func() {}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	sampleHost = func() HostSample {
		calls++
		if calls == 2 {
			cancel()
		}
		return HostSample{CPUs: 4, Load5: 2, SwapUsed: 20, pressureReason: func() string { return "" }}
	}
	doc := d.drain(t, ctx)
	if doc.State != DrainSignaled || d.runCalls != 0 || d.record(t).State != RequestPending {
		t.Fatalf("cancelled recovery proceeded: calls=%d document=%+v", d.runCalls, doc)
	}
}

func TestDrainLoadRecoveryDoesNotWaitAcrossYield(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	now := kst(t, "16:30")
	queueNow = func() time.Time { return now }
	d.opts.YieldAt = now.Add(5 * time.Second)
	oldTicks := recoveryTicks
	t.Cleanup(func() { recoveryTicks = oldTicks })
	recoveryTicks = func(time.Duration) (<-chan time.Time, func()) {
		t.Fatal("recovery started without enough time before yield")
		return nil, func() {}
	}
	sampleHost = func() HostSample {
		return HostSample{CPUs: 4, Load5: 2, SwapUsed: 20, pressureReason: func() string { return "" }}
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainLoadHigh || d.runCalls != 0 || d.record(t).State != RequestPending {
		t.Fatalf("insufficient yield window proceeded: calls=%d document=%+v", d.runCalls, doc)
	}
}

func TestLoadRecoveryBudgetRespectsBacklogAndRetryAge(t *testing.T) {
	now := kst(t, "17:00")
	d := drainer{sched: mustSchedule(t, adrSchedule), excluded: map[string]bool{"excluded": true}}
	old := now.Add(-time.Hour)
	recent := old.Add(time.Second)
	for _, tc := range []struct {
		name   string
		record QueueRequestRecord
		want   time.Duration
	}{
		{"one hour", QueueRequestRecord{State: RequestPending, RequestedAt: old}, 5 * time.Minute},
		{"recent", QueueRequestRecord{State: RequestPending, RequestedAt: recent}, time.Minute},
		{"unknown", QueueRequestRecord{State: RequestPending}, time.Minute},
		{"future", QueueRequestRecord{State: RequestPending, RequestedAt: now.Add(time.Hour)}, time.Minute},
		{"excluded", QueueRequestRecord{State: RequestPending, ID: "excluded", RequestedAt: old}, time.Minute},
		{"completed", QueueRequestRecord{State: RequestPass, RequestedAt: old}, time.Minute},
		{"recent retry", QueueRequestRecord{State: RequestPending, RequestedAt: old, Attempts: 1, RetryQueuedAt: recent}, time.Minute},
		{"legacy retry", QueueRequestRecord{State: RequestPending, RequestedAt: old, Attempts: 1}, time.Minute},
		{"old retry", QueueRequestRecord{State: RequestPending, RequestedAt: old.Add(-time.Hour), Attempts: 1, RetryQueuedAt: old}, 5 * time.Minute},
		{"backoff", QueueRequestRecord{State: RequestPending, RequestedAt: old.Add(-time.Hour), Attempts: 2, RetryQueuedAt: old, Reason: "timed_out", Estimate: RequestEstimate{Timeout: "2h"}}, time.Minute},
	} {
		records := []QueueRequestRecord{{State: RequestPending, RequestedAt: now}, tc.record}
		if got := d.recoveryBudget(modeLoad, now, records); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
		if got := d.recoveryBudget(modeOpen, now, records); got != time.Minute {
			t.Errorf("%s: open recovery extended to %v", tc.name, got)
		}
	}
	d.sched.retry = 30 * time.Second
	if got := d.recoveryBudget(modeLoad, now, []QueueRequestRecord{{State: RequestPending, RequestedAt: old}}); got != 30*time.Second {
		t.Fatalf("short custom interval changed to %v", got)
	}
}

func TestIdleExtensionUsesLateEvidence(t *testing.T) {
	for _, tc := range []struct {
		name            string
		idle            int
		recoverAt, want time.Duration
		wantProbes      int
	}{
		{"early recovery", 100, 0, 20 * time.Second, 0},
		{"busy near deadline", 0, 6 * time.Minute, 5 * time.Minute, 1},
		{"idle near deadline", 100, 6 * time.Minute, 6*time.Minute + 10*time.Second, 1},
		{"idle cannot admit high load", 100, 11 * time.Minute, 10 * time.Minute, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				window := kst(t, "17:00")
				oldNow, oldSample, oldIdle := queueNow, sampleHost, recoveryIdle
				defer func() { queueNow, sampleHost, recoveryIdle = oldNow, oldSample, oldIdle }()
				queueNow = func() time.Time { return window.Add(time.Since(start)) }
				sampleHost = func() HostSample {
					h := HostSample{CPUs: runtime.NumCPU(), pressureReason: func() string { return "" }}
					if time.Since(start) < tc.recoverAt {
						h.Load5 = float64(h.CPUs)
					}
					return h
				}
				probes := 0
				recoveryIdle = func(context.Context) (int, bool) {
					probes++
					if elapsed := time.Since(start); elapsed < 4*time.Minute+55*time.Second || elapsed >= 5*time.Minute {
						t.Fatalf("idle measured at %v", elapsed)
					}
					time.Sleep(2 * time.Second)
					return tc.idle, true
				}
				d := drainer{sched: mustSchedule(t, adrSchedule), host: sampleHost()}
				records := []QueueRequestRecord{{State: RequestPending, RequestedAt: window.Add(-time.Hour)}}
				ok := d.recoverPressure(t.Context(), modeLoad, records, true)
				if elapsed := time.Since(start); elapsed != tc.want || probes != tc.wantProbes || ok != (tc.recoverAt < tc.want) {
					t.Fatalf("elapsed=%v probes=%d recovered=%v", elapsed, probes, ok)
				}
			})
		})
	}
}

func TestDrainRechecksSharedSwapHold(t *testing.T) {
	const ceiling = 8589934592
	for _, tc := range []struct {
		class, at     string
		lightRecovery bool
		clearAfter    int32
	}{
		{"light", "10:00", true, 0},  // light can recover above the ceiling
		{"light", "03:00", false, 2}, // disabled exception needs actual swap relief
		{"heavy", "16:30", true, 2},  // a normal pressure reading alone is insufficient
	} {
		t.Run(tc.class+tc.at, func(t *testing.T) {
			spec := strings.Replace(intakeConfig, "class: heavy", "class: "+tc.class, 1)
			d := newDrainFixtureWith(t, map[string]string{"dva.yml": spec})
			if tc.lightRecovery {
				d.opts.SchedulePath = writeSchedule(t, strings.Replace(adrSchedule, `"max_swap_used_bytes"`, `"allow_light_pressure_recovery":true,"max_swap_used_bytes"`, 1))
			}
			d.stubRun(t, "succeeded", false)
			now := kst(t, tc.at)
			setNow := d.setClock(now)
			oldTicks := recoveryTicks
			t.Cleanup(func() { recoveryTicks = oldTicks })
			var observing atomic.Bool
			var count atomic.Int32
			recoveryTicks = func(time.Duration) (<-chan time.Time, func()) {
				if observing.Swap(true) {
					t.Fatal("second recovery loop")
				}
				ticks := make(chan time.Time, 4)
				for range 4 {
					ticks <- now
				}
				return ticks, func() {
					if got := count.Load(); got != tc.clearAfter+2 {
						t.Errorf("observed %d samples, want %d", got, tc.clearAfter+2)
					}
				}
			}
			sampleHost = func() HostSample {
				h := HostSample{CPUs: 4, SwapUsed: ceiling, pressureReason: func() string { return memoryWarning }}
				if observing.Load() {
					n := count.Add(1)
					setNow(now.Add(time.Duration(n) * 10 * time.Second))
					h.pressureReason = func() string { return "" }
					if tc.clearAfter > 0 && n > tc.clearAfter {
						h.SwapUsed--
					}
				}
				return h
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			doc := d.drain(t, ctx)
			rec := d.record(t)
			if !observing.Load() || d.runCalls != 1 || rec.State != RequestPass || rec.Attempts != 1 {
				t.Fatalf("calls=%d state=%s attempts=%d doc=%+v", d.runCalls, rec.State, rec.Attempts, doc)
			}
		})
	}
}

func TestSharedSwapRecoveryNeedsRunnableWork(t *testing.T) {
	d := drainer{sched: mustSchedule(t, adrSchedule)}
	now := kst(t, "10:00")
	h := HostSample{CPUs: 4, SwapUsed: d.sched.Load.MaxSwapUsedBytes, pressureReason: func() string { return memoryWarning }}
	r := QueueRequestRecord{State: RequestPending, Estimate: RequestEstimate{Class: "heavy"}}
	check := func(want bool) {
		t.Helper()
		if _, ok := d.hostRecovery(now, h, []QueueRequestRecord{r}, modeFocus); ok != want {
			t.Fatalf("recovery=%t want %t", ok, want)
		}
	}
	check(false)
	r.Estimate.Class = "light"
	check(true)
	r.RequestedAt = now
	r.QueueDebounce = time.Minute
	r.QueueMaxWait = time.Hour
	check(false)
	r.QueueDebounce = 0
	h.pressureReason = nil
	check(false)
}

func TestHeavyWarningObservationDoesNotAdmit(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	s.FocusHeavyWorkers = 1
	d := drainer{sched: s.ForAsyncDrain()}
	now := kst(t, "16:30")
	h := HostSample{CPUs: 4, Load5: 4, SwapUsed: 1, pressureReason: func() string { return memoryWarning }}
	r := QueueRequestRecord{State: RequestPending, RequestedAt: now.Add(-time.Hour), Estimate: RequestEstimate{Class: "heavy"}}
	rows := []QueueRequestRecord{r}
	if heavy, ok := d.hostRecovery(now, h, rows, modeLoad); !heavy || !ok || d.canRecheckLoad(now, h, rows) || d.sched.Gate(now, true, 0, h).Start {
		t.Fatal("combined warning must allow observation only")
	}
	if d.observeHeavyWarning(now.Add(-time.Second), h, rows) || d.observeHeavyWarning(now, h, append(rows, QueueRequestRecord{State: RequestPending, Estimate: RequestEstimate{Class: "light"}})) {
		t.Fatal("recent or mixed queue qualified")
	}
	for _, reason := range []string{"critical memory pressure", "rapidly increasing swap use", "device pressure unavailable"} {
		bad := h
		bad.pressureReason = func() string { return reason }
		if _, ok := d.hostRecovery(now, bad, rows, modeLoad); ok {
			t.Fatal(reason)
		}
	}
	focus := kst(t, "10:00")
	rows[0].RequestedAt = focus.Add(-time.Hour)
	d.host = h
	if got := d.recoveryBudget(modeFocus, focus, rows); got != 5*time.Minute {
		t.Fatal(got)
	}
	d.sched = s
	if d.observeHeavyWarning(focus, h, rows) || d.observeHeavyWarning(now, h, rows) {
		t.Fatal("synchronous warning recovery")
	}
	var samples recoverySamples
	h.Load5 = 0
	if samples.observeClass(s, now, h, true, false) || samples.observeClass(s, now.Add(10*time.Second), h, true, false) {
		t.Fatal("warning admitted")
	}
	h.pressureReason = func() string { return "" }
	if samples.observeClass(s, now.Add(20*time.Second), h, true, false) || !samples.observeClass(s, now.Add(30*time.Second), h, true, false) {
		t.Fatal("two clear samples required")
	}
}

func TestHeavyRecoveryNoticesNewShortLightRequest(t *testing.T) {
	f := newDrainFixture(t)
	if _, err := f.store.update(f.rec.ID, func(r *QueueRequestRecord) error {
		r.Estimate = RequestEstimate{Class: "light", Timeout: "10s", WaitTimeout: "1m", Cores: 1}
		r.QueueDebounce = 0
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		start, window := time.Now(), kst(t, "16:30")
		oldNow, oldHost := queueNow, sampleHost
		defer func() { queueNow, sampleHost = oldNow, oldHost }()
		queueNow = func() time.Time { return window.Add(time.Since(start)) }
		sampleHost = func() HostSample {
			h := HostSample{CPUs: 4, Load5: 4, pressureReason: func() string { return "" }}
			if time.Since(start) >= 20*time.Second {
				h.SwapUsed = 1
			}
			return h
		}
		d := drainer{paths: f.paths, sched: mustSchedule(t, adrSchedule).ForAsyncDrain()}
		records := []QueueRequestRecord{{ID: "old", State: RequestPending, Estimate: RequestEstimate{Class: "heavy"}}}
		// The second sample has rising swap. Only the third can complete
		// a stable pair, even though CPU load remains above both thresholds.
		if ok := d.recoverPressure(t.Context(), modeLoad, records, true); !ok || time.Since(start) != 30*time.Second {
			t.Fatalf("restart=%t after %v", ok, time.Since(start))
		}
	})
}

func TestHeavyRecoveryNoticesNewLightRequest(t *testing.T) {
	f := newDrainFixture(t)
	if _, err := f.store.update(f.rec.ID, func(r *QueueRequestRecord) error {
		r.Estimate.Class = "light"
		r.QueueDebounce = 0
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		start, window := time.Now(), kst(t, "16:30")
		oldNow, oldHost := queueNow, sampleHost
		defer func() { queueNow, sampleHost = oldNow, oldHost }()
		queueNow = func() time.Time { return window.Add(time.Since(start)) }
		sampleHost = func() HostSample { return HostSample{CPUs: 4, Load5: 2, pressureReason: func() string { return "" }} }
		d := drainer{paths: f.paths, sched: mustSchedule(t, adrSchedule)}
		limit := 0.6
		d.sched.Load.MaxLightLoad5PerCPU = &limit
		// The initial snapshot predates the light request now in the store.
		records := []QueueRequestRecord{{ID: "old", State: RequestPending, Estimate: RequestEstimate{Class: "heavy"}}}
		if ok := d.recoverPressure(t.Context(), modeLoad, records, true); !ok || time.Since(start) != 20*time.Second {
			t.Fatalf("restart=%t after %v", ok, time.Since(start))
		}
	})
}
