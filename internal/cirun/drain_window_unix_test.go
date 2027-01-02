//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// In adrSchedule grace is 5s and min_wait 1m. A profile with wait_timeout 10s
// and timeout T has L = T + 15s, R = T + 5s and min_wait + R = T + 65s, so
// max(L, min_wait + R) is T + 65s.
func heavyLimits(timeout time.Duration) ProfileLimits {
	return ProfileLimits{Timeout: timeout, WaitTimeout: 10 * time.Second}
}

// A real Run under the watchdog must persist a canceled receipt after its
// already-started step is stopped at the window boundary.
func TestDrainWatchdogRecordsCanceledRun(t *testing.T) {
	t.Setenv("DVA_RESOURCE_POLICY", "")
	t.Setenv("DVA_RESOURCE_SUPERVISED", "")
	t.Setenv("DVA_CI_PARENT_RUN", "")
	s := mustSchedule(t, strings.Replace(adrSchedule, `"watchdog_interval": "10s"`, `"watchdog_interval": "10ms"`, 1))
	old := queueNow
	t.Cleanup(func() { queueNow = old })
	var late atomic.Bool
	before, after := kst(t, "08:59"), kst(t, "09:00").Add(5*time.Second)
	queueNow = func() time.Time {
		if late.Load() {
			return after
		}
		return before
	}
	root, state := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	runCtx, watch := drainWatchdog(ctx, s, true)
	defer watch.stop()
	type result struct {
		report Report
		err    error
	}
	done := make(chan result, 1)
	go func() {
		r, err := Run(runCtx, Options{Root: root, ProfileName: "watchdog", StateDir: state, lockDirectory: state,
			Profile: config.CIProfile{Timeout: "30s", MaxParallel: 1,
				Steps: []config.CIStep{{Name: "held", Run: "touch started; exec sleep 30"}}}})
		done <- result{r, err}
	}()
	for {
		if _, err := os.Stat(filepath.Join(root, "started")); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case got := <-done:
			t.Fatalf("run stopped before the watchdog fired: %+v, %v", got.report, got.err)
		case <-ctx.Done():
			t.Fatal("step did not start before deadline")
		case <-time.After(10 * time.Millisecond):
		}
	}
	late.Store(true)
	select {
	case got := <-done:
		if !errors.Is(got.err, context.Canceled) || got.report.ID == "" || got.report.Status != "canceled" {
			t.Fatalf("run = %+v, err = %v", got.report, got.err)
		}
		if cause := context.Cause(runCtx); cause != errWindowBoundary {
			t.Fatalf("watchdog cause = %v", cause)
		}
		receipts, err := Status(state)
		if err != nil || len(receipts) != 1 || receipts[0].ID != got.report.ID || receipts[0].Status != "canceled" {
			t.Fatalf("receipts = %+v, err = %v", receipts, err)
		}
	case <-ctx.Done():
		t.Fatal("watchdog did not stop the running step")
	}
}

// exceeds_window compares max(L, min_wait + R) with the longest heavy room
// in the next seven days, «더 길면» only: in KST that room is 16:00 to 09:00,
// 17h, so T + 65s = 17h still fits.
func TestDrainExceedsWindow(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	now := kst(t, "10:00")
	fit := 17*time.Hour - 65*time.Second
	for _, tc := range []struct {
		name   string
		heavy  bool
		limits ProfileLimits
		want   bool
	}{
		{"exactly the room", true, heavyLimits(fit), false},
		{"one second over", true, heavyLimits(fit + time.Second), true},
		// L = 16h59m15s fits, min_wait + R = 17h0m5s does not.
		{"min_wait decides", true, heavyLimits(16*time.Hour + 59*time.Minute), true},
		{"not heavy", false, heavyLimits(48 * time.Hour), false},
		{"resolved timeout 0", true, ProfileLimits{WaitTimeout: 10 * time.Second}, false},
		{"no wait_timeout is the pick's error", true, ProfileLimits{Timeout: 48 * time.Hour}, false},
	} {
		if got := drainExceedsWindow(s, now, tc.heavy, tc.limits); got != tc.want {
			t.Errorf("%s: exceeds_window = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The fall-back night in New York, 16:00 EDT 2026-10-31 to 09:00 EST
// 2026-11-01, is 18 real hours; every other night is 17h. A heavy limit that
// fits only that night (max(L, min_wait + R) = 17h30m) is picked from seven
// days before the night starts, and is exceeds_window on any other day.
func TestDrainExceedsWindowFallBackNight(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	s := mustSchedule(t, strings.Replace(adrSchedule, "Asia/Seoul", "America/New_York", 1))
	limits := heavyLimits(17*time.Hour + 30*time.Minute - 65*time.Second)
	for _, tc := range []struct {
		name string
		now  time.Time
		want bool
	}{
		{"the eve", time.Date(2026, 10, 31, 12, 0, 0, 0, ny), false},
		{"seven days before the night", time.Date(2026, 10, 24, 16, 0, 0, 0, ny), false},
		{"a minute earlier", time.Date(2026, 10, 24, 15, 59, 0, 0, ny), true},
		{"the week before", time.Date(2026, 10, 20, 12, 0, 0, 0, ny), true},
		{"the night after", time.Date(2026, 11, 1, 12, 0, 0, 0, ny), true},
	} {
		if got := drainExceedsWindow(s, tc.now, true, limits); got != tc.want {
			t.Errorf("%s: exceeds_window = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The pick: Gate with L, then for heavy now + W + R ≤ B with W =
// max(wait_timeout, min_wait), raised in an open window to B − now − R. B is
// 09:00 KST.
func TestDrainPick(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	busy := HostSample{Load5: 4, CPUs: 8}
	minute := heavyLimits(time.Minute)
	for _, tc := range []struct {
		name   string
		at     string
		heavy  bool
		limits ProfileLimits
		host   HostSample
		start  bool
		reason string
		mode   string
		wait   time.Duration
	}{
		// 6h to B − R (1m5s): the one open-window admission ends at 08:58:55.
		{"heavy open", "03:00", true, minute, idleHost, true, "", modeOpen, 6*time.Hour - 65*time.Second},
		{"light open", "03:00", false, minute, idleHost, true, "", modeOpen, time.Minute},
		{"heavy load", "16:00", true, minute, idleHost, true, "", modeLoad, time.Minute},
		{"light focus", "10:00", false, minute, idleHost, true, "", modeFocus, time.Minute},
		{"heavy focus", "10:00", true, minute, idleHost, false, "focus window", modeFocus, 0},
		{"light load over", "16:30", false, minute, busy, false, "5-minute load", modeLoad, 0},
		// Gate passes (08:59:15 ≤ 09:00), now + 1m + 1m5s does not.
		{"heavy load near B", "08:58", true, minute, idleHost, false, ReasonWindowBoundary, modeLoad, 0},
		{"heavy load fits B", "08:57", true, minute, idleHost, true, "", modeLoad, time.Minute},
		// L = 5h59m15s passes Gate; B − now − R = 55s is below min_wait, so
		// W = 1m and now + W + R is 5s past B.
		{"min_wait past B", "03:00", true, heavyLimits(5*time.Hour + 59*time.Minute), idleHost, false, ReasonWindowBoundary, modeOpen, 0},
		{"open room above min_wait", "03:00", true, heavyLimits(5*time.Hour + 58*time.Minute), idleHost, true, "", modeOpen, 115 * time.Second},
	} {
		now := kst(t, tc.at)
		d, err := drainPick(s, now, tc.heavy, tc.limits, tc.host)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if d.Start != tc.start || !strings.Contains(d.Reason, tc.reason) || d.Mode != tc.mode || d.Wait != tc.wait {
			t.Errorf("%s: pick = %+v, want start %v reason %q mode %s wait %s", tc.name, d, tc.start, tc.reason, tc.mode, tc.wait)
			continue
		}
		if tc.start && (!d.Deadline.Equal(now.Add(tc.wait)) || d.Remaining != tc.limits.Timeout+5*time.Second) {
			t.Errorf("%s: deadline %s remaining %s", tc.name, d.Deadline, d.Remaining)
		}
		if tc.reason == ReasonWindowBoundary && !strings.Contains(d.Detail, "focus window") {
			t.Errorf("%s: detail %q", tc.name, d.Detail)
		}
	}
	if _, err := drainPick(s, kst(t, "03:00"), true, ProfileLimits{Timeout: time.Minute}, idleHost); err == nil {
		t.Error("a pick without wait_timeout did not report the missing limit")
	}
}

func TestAsyncDrainLoadTiers(t *testing.T) {
	s := mustSchedule(t, adrSchedule).ForAsyncDrain()
	medium := 0.6
	s.Load.MaxLightLoad5PerCPU = &medium
	now := kst(t, "17:00")
	host := HostSample{CPUs: 8, Load5: 5, pressureReason: func() string { return "" }}
	for _, tc := range []struct {
		name, class, timeout string
		cores                int
		start                bool
	}{
		{"default core", "light", "10s", 0, true},
		{"explicit core", "light", "1s", 1, true},
		{"over limit", "light", "10s1ns", 1, false},
		{"multiple cores", "light", "1s", 2, false},
		{"invalid cores", "light", "1s", -1, false},
		{"heavy", "heavy", "1s", 1, false},
		{"unknown", "", "1s", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			est := RequestEstimate{Class: tc.class, Timeout: tc.timeout, WaitTimeout: "5m", Cores: tc.cores}
			rows := []QueueRequestRecord{{State: RequestPending, Estimate: est}}
			if got := QueueHostGate(s, now, host, rows); got.Start != tc.start {
				t.Fatalf("host gate: %+v", got)
			}
			limits, err := estimateLimits(est)
			if err != nil {
				t.Fatal(err)
			}
			heavy := tc.class == "heavy"
			pick, err := drainPick(s, now, heavy, limits, host)
			if err != nil || pick.Start != tc.start {
				t.Fatalf("pick: %+v, %v", pick, err)
			}
			for _, remaining := range []time.Duration{pick.Remaining, pick.Remaining + time.Minute} {
				state, reason := drainRefusal(s, now, heavy, remaining, host, pick.shortLight)
				if (state == "") != tc.start {
					t.Fatalf("recheck with %s: %s %s", remaining, state, reason)
				}
			}
			if s.permitsCompanion(now, host) {
				t.Fatal("a concurrent worker must still satisfy the light threshold")
			}
		})
	}
	host.Load5 = 4
	est := RequestEstimate{Class: "light", Timeout: "1m", WaitTimeout: "1m"}
	limits, err := estimateLimits(est)
	if err != nil {
		t.Fatal(err)
	}
	if pick, err := drainPick(s, now, false, limits, host); err != nil || !pick.Start || s.Gate(now, true, 0, host).Start {
		t.Fatalf("medium should start between the thresholds: %+v, %v", pick, err)
	}
}

func TestShortLightRequiresHealthyHostAndReadyEstimate(t *testing.T) {
	s := mustSchedule(t, adrSchedule).ForAsyncDrain()
	now := kst(t, "17:00")
	est := RequestEstimate{Class: "light", Timeout: "10s", WaitTimeout: "1m"}
	row := QueueRequestRecord{State: RequestPending, Estimate: est, RequestedAt: now}
	host := HostSample{CPUs: 8, Load5: 10, pressureReason: func() string { return "" }}
	for name, bad := range map[string]HostSample{
		"probe error":      {Err: errors.New("unavailable"), CPUs: 8, Load5: 10, pressureReason: host.pressureReason},
		"no pressure":      {CPUs: 8, Load5: 10},
		"pressure warning": {CPUs: 8, Load5: 10, pressureReason: func() string { return memoryWarning }},
		"swap":             {CPUs: 8, Load5: 10, SwapUsed: s.Load.MaxSwapUsedBytes, pressureReason: host.pressureReason},
		"negative swap":    {CPUs: 8, Load5: 10, SwapUsed: -1, pressureReason: host.pressureReason},
		"negative load":    {CPUs: 8, Load5: -1, pressureReason: host.pressureReason},
		"invalid load":     {CPUs: 8, Load5: math.NaN(), pressureReason: host.pressureReason},
		"infinite load":    {CPUs: 8, Load5: math.Inf(1), pressureReason: host.pressureReason},
		"missing CPUs":     {Load5: 10, pressureReason: host.pressureReason},
	} {
		if QueueHostGate(s, now, bad, []QueueRequestRecord{row}).Start {
			t.Errorf("%s opened the shared gate", name)
		}
		if state, _ := drainRefusal(s, now, false, time.Minute, bad, true); state != DrainLoadHigh {
			t.Errorf("%s recheck: %s", name, state)
		}
	}
	for _, invalid := range []string{"", "0s", "-1s", "invalid"} {
		row.Estimate.Timeout = invalid
		if QueueHostGate(s, now, host, []QueueRequestRecord{row}).Start {
			t.Errorf("timeout %q opened the gate", invalid)
		}
	}
	row.Estimate = est
	row.QueueDebounce = time.Minute
	if QueueHostGate(s, now, host, []QueueRequestRecord{row}).Start {
		t.Fatal("debounced request opened the gate")
	}
	row.QueueDebounce = 0
	row.DrainEstimate = &RequestEstimate{Class: "heavy", Timeout: "1s", WaitTimeout: "1m"}
	if QueueHostGate(s, now, host, []QueueRequestRecord{row}).Start {
		t.Fatal("stale light estimate overrode the pinned heavy profile")
	}
	if QueueHostGate(mustSchedule(t, adrSchedule), now, host, []QueueRequestRecord{{State: RequestPending, Estimate: est}}).Start {
		t.Fatal("synchronous queue received the drain exemption")
	}
}

// A refusal between attempts and at the re-check is contended for the window
// and load_high for the host; when both refuse, Gate's window check decides.
func TestDrainRecheck(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	busy := HostSample{Load5: 4, CPUs: 8}
	swapped := HostSample{CPUs: 8, SwapUsed: 8589934592}
	r := 65 * time.Second
	at := func(hhmmss string) time.Time {
		t.Helper()
		d, err := time.ParseDuration(strings.Replace(strings.Replace(hhmmss, ":", "h", 1), ":", "m", 1) + "s")
		if err != nil {
			t.Fatal(err)
		}
		return kst(t, "00:00").Add(d)
	}
	for _, tc := range []struct {
		name  string
		now   time.Time
		heavy bool
		host  HostSample
		want  string
	}{
		{"open idle", at("03:00:00"), true, idleHost, ""},
		{"heavy focus", at("10:00:00"), true, idleHost, DrainContended},
		{"heavy run reaches B", at("08:59:30"), true, idleHost, DrainContended},
		{"window before host", at("08:59:30"), true, swapped, DrainContended},
		{"swap", at("03:00:00"), true, swapped, DrainLoadHigh},
		{"load window over", at("16:30:00"), false, busy, DrainLoadHigh},
		{"light in focus", at("10:00:00"), false, idleHost, ""},
	} {
		state, reason := drainRefusal(s, tc.now, tc.heavy, r, tc.host, false)
		if state != tc.want || (state != "") != (reason != "") {
			t.Errorf("%s: re-check = %q (%s), want %q", tc.name, state, reason, tc.want)
		}
	}
}

// The watchdog cancels a heavy run once the wall clock is at or past B, with
// the window it read, and never watches other runs.
func TestDrainWatchdog(t *testing.T) {
	s := mustSchedule(t, strings.Replace(adrSchedule, `"watchdog_interval": "10s"`, `"watchdog_interval": "10ms"`, 1))
	old := queueNow
	t.Cleanup(func() { queueNow = old })
	var late atomic.Bool
	before, after := kst(t, "08:59"), kst(t, "09:00").Add(5*time.Second)
	queueNow = func() time.Time {
		if late.Load() {
			return after
		}
		return before
	}

	t.Run("heavy is cut at B", func(t *testing.T) {
		late.Store(false)
		runCtx, w := drainWatchdog(context.Background(), s, true)
		late.Store(true)
		select {
		case <-runCtx.Done():
		case <-time.After(10 * time.Second):
			t.Fatal("the watchdog did not cut the run past B")
		}
		if cause := context.Cause(runCtx); cause != errWindowBoundary {
			t.Fatalf("cause = %v", cause)
		}
		w.stop()
		if fired, mode := w.result(); !fired || mode != modeFocus {
			t.Fatalf("result = %v %s", fired, mode)
		}
	})
	t.Run("heavy before B", func(t *testing.T) {
		late.Store(false)
		runCtx, w := drainWatchdog(context.Background(), s, true)
		time.Sleep(50 * time.Millisecond)
		if runCtx.Err() != nil {
			t.Fatal("the watchdog cut a run before B")
		}
		w.stop()
		if fired, _ := w.result(); fired {
			t.Fatal("the watchdog fired before B")
		}
	})
	t.Run("not heavy", func(t *testing.T) {
		late.Store(true)
		ctx := context.Background()
		runCtx, w := drainWatchdog(ctx, s, false)
		if runCtx != ctx {
			t.Fatal("a run that is not heavy got a watched context")
		}
		w.stop()
		if fired, _ := w.result(); fired {
			t.Fatal("the watchdog fired for a run that is not heavy")
		}
	})
}
