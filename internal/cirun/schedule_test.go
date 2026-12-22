//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// adrSchedule is an example schedule in the devenv ADR-0013 shape, not a copy
// of any host's file: open 02–08, load 08–09 and 16–02, focus 09–16 (KST).
const adrSchedule = `{
  "version": 1,
  "timezone": "Asia/Seoul",
  "windows": [
    {"start": "02:00", "end": "08:00", "mode": "open"},
    {"start": "08:00", "end": "09:00", "mode": "load"},
    {"start": "09:00", "end": "16:00", "mode": "focus"},
    {"start": "16:00", "end": "02:00", "mode": "load"}
  ],
  "load": {"max_load5_per_cpu": 0.25, "max_swap_used_bytes": 8589934592},
  "grace": "5s",
  "min_wait": "1m",
  "try_wait": "30s",
  "retry_interval": "1m",
  "watchdog_interval": "10s",
  "retention": "168h",
  "max_attempts": 3
}`

func TestLightLoadThreshold(t *testing.T) {
	config := strings.Replace(adrSchedule, `"max_load5_per_cpu": 0.25`, `"max_load5_per_cpu": 0.25, "max_light_load5_per_cpu": 0.6`, 1)
	s := mustSchedule(t, config)
	host := HostSample{CPUs: 4, Load5: 2, SwapUsed: 0}
	if !s.Gate(kst(t, "17:00"), false, time.Minute, host).Start {
		t.Fatal("light request should pass its limit")
	}
	if s.Gate(kst(t, "17:00"), true, time.Minute, host).Start {
		t.Fatal("heavy request should retain its limit")
	}
	if HostGate(s, kst(t, "17:00"), host).Start != true {
		t.Fatal("initial host gate should allow eligible light requests")
	}
	host.Load5 = 2.4
	if s.Gate(kst(t, "17:00"), false, time.Minute, host).Start {
		t.Fatal("limit is exclusive")
	}
	legacy := mustSchedule(t, adrSchedule)
	host.Load5 = 2
	if legacy.Gate(kst(t, "17:00"), false, time.Minute, host).Start {
		t.Fatal("omitted override should retain legacy limit")
	}
	for _, value := range []string{"null", "0", "0.2", `"0.6"`} {
		input := strings.Replace(adrSchedule, `"max_load5_per_cpu": 0.25`, `"max_load5_per_cpu": 0.25, "max_light_load5_per_cpu": `+value, 1)
		if _, err := ReadSchedule(writeSchedule(t, input)); err == nil {
			t.Fatalf("accepted invalid light limit %s", value)
		}
	}
}

func writeSchedule(t *testing.T, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "schedule.json")
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLightPressureRecovery(t *testing.T) {
	s := mustSchedule(t, strings.Replace(adrSchedule, `"max_swap_used_bytes"`, `"allow_light_pressure_recovery":true,"max_swap_used_bytes"`, 1))
	host := HostSample{CPUs: 8, SwapUsed: s.Load.MaxSwapUsedBytes}
	gate := func(at string, heavy bool) GateDecision {
		return s.Gate(kst(t, at), heavy, time.Minute, host)
	}
	if gate("03:00", false).Start {
		t.Fatal("missing probe admitted light work")
	}
	for _, reason := range []string{memoryWarning, "critical memory pressure", "rapidly increasing swap use", "device pressure unavailable"} {
		host.pressureReason = func() string { return reason }
		if d := gate("03:00", false); d.Start || d.preclaimHold != holdPressure || !strings.Contains(d.Reason, reason) {
			t.Fatalf("expected hold for %s, got %+v", reason, d)
		}
	}
	host.pressureReason = func() string { return "" }
	if !gate("03:00", false).Start || !gate("10:00", false).Start || gate("03:00", true).Start {
		t.Fatal("only light work may recover")
	}
	host.Load5 = 8
	if d := gate("20:00", false); d.Start || !strings.Contains(d.Reason, "CPU") {
		t.Fatalf("load ceiling must still apply: %+v", d)
	}
	s.Load.AllowLightPressureRecovery = false
	if gate("03:00", false).Start {
		t.Fatal("legacy policy must retain the swap ceiling")
	}
}

func mustSchedule(t *testing.T, data string) *Schedule {
	t.Helper()
	s, err := ReadSchedule(writeSchedule(t, data))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func kst(t *testing.T, hhmm string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", "2026-12-07 "+hhmm, loc)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

var idleHost = HostSample{Load5: 0, CPUs: 8, SwapUsed: 0}

func TestScheduleWindowBoundaries(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	for _, tc := range []struct {
		at, mode string
	}{
		{"01:59", modeLoad}, {"02:00", modeOpen}, {"07:59", modeOpen}, {"08:00", modeLoad},
		{"08:59", modeLoad}, {"09:00", modeFocus}, {"15:59", modeFocus}, {"16:00", modeLoad},
	} {
		if mode := s.ModeAt(kst(t, tc.at)); mode != tc.mode {
			t.Errorf("%s: mode %s, want %s", tc.at, mode, tc.mode)
		}
	}
}

func TestSwapCeilingPreclaimHold(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	swapped := HostSample{CPUs: 8, SwapUsed: s.Load.MaxSwapUsedBytes, pressureReason: func() string { return memoryWarning }}
	for _, heavy := range []bool{false, true} {
		d := s.Gate(kst(t, "03:00"), heavy, time.Minute, swapped)
		if d.Start || d.preclaimHold != holdSwap || !strings.Contains(d.Reason, "swap used") {
			t.Fatalf("heavy=%v swap ceiling: %+v", heavy, d)
		}
	}
	if !pressureSupported() {
		return
	}
	below := HostSample{CPUs: 8, SwapUsed: 0, pressureReason: func() string { return memoryWarning }}
	d := s.Gate(kst(t, "03:00"), true, time.Minute, below)
	if d.Start || d.preclaimHold != holdPressure || !strings.Contains(d.Reason, "heavy device pressure") {
		t.Fatalf("device pressure: %+v", d)
	}
}

func TestScheduleGate(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	busy := HostSample{Load5: 4, CPUs: 8}
	swapped := HostSample{CPUs: 8, SwapUsed: 8589934592}
	unreadable := HostSample{Err: errors.New("no sysctl")}
	for _, tc := range []struct {
		name  string
		at    string
		heavy bool
		limit time.Duration
		host  HostSample
		start bool
		why   string
	}{
		{"heavy held in focus", "09:00", true, time.Minute, idleHost, false, "focus"},
		{"light runs in focus", "10:00", false, time.Minute, busy, true, ""},
		{"heavy open ends exactly at focus", "07:00", true, 2 * time.Hour, idleHost, true, ""},
		{"heavy would cross into focus", "07:00", true, 2*time.Hour + time.Second, idleHost, false, "reaches the focus window"},
		{"open ignores load", "03:00", true, time.Hour, busy, true, ""},
		{"load window needs low load", "16:00", true, time.Hour, busy, false, "load per CPU"},
		{"load window light needs low load", "08:30", false, time.Minute, busy, false, "load per CPU"},
		{"load window idle", "16:00", true, time.Hour, idleHost, true, ""},
		{"swap at limit holds in open", "03:00", false, time.Minute, swapped, false, "swap"},
		{"swap at limit holds in focus", "10:00", false, time.Minute, swapped, false, "swap"},
		{"unreadable host holds", "03:00", false, time.Minute, unreadable, false, "unreadable"},
		{"heavy at night crosses to next focus", "23:00", true, 10*time.Hour + time.Second, idleHost, false, "reaches the focus window"},
	} {
		d := s.Gate(kst(t, tc.at), tc.heavy, tc.limit, tc.host)
		if d.Start != tc.start || !strings.Contains(d.Reason, tc.why) {
			t.Errorf("%s: %+v, want start=%v reason containing %q", tc.name, d, tc.start, tc.why)
		}
	}
}

func TestScheduleDaylightSavingTime(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-03-08 02:30 does not exist: the window starts when the gap ends.
	spring := time.Date(2026, 3, 8, 12, 0, 0, 0, ny)
	if got, want := wallInstant(spring, 2*60+30, ny), time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("skipped 02:30 = %s, want %s", got.UTC(), want)
	}
	// 2026-11-01 01:30 happens twice: the earlier (EDT) instant counts.
	fall := time.Date(2026, 11, 1, 12, 0, 0, 0, ny)
	if got, want := wallInstant(fall, 90, ny), time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("repeated 01:30 = %s, want %s", got.UTC(), want)
	}
	// Times next to a transition are not moved.
	if got, want := wallInstant(fall, 3*60, ny), time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("03:00 after fall back = %s, want %s", got.UTC(), want)
	}
	s := mustSchedule(t, strings.Replace(adrSchedule, "Asia/Seoul", "America/New_York", 1))
	// 08:00 EDT on the spring-forward day is load; 01:59 EST is load too.
	if mode := s.ModeAt(time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)); mode != modeLoad {
		t.Errorf("08:00 EDT mode %s, want load", mode)
	}
	if mode := s.ModeAt(time.Date(2026, 3, 8, 7, 0, 0, 0, time.UTC)); mode != modeOpen {
		t.Errorf("03:00 EDT mode %s, want open", mode)
	}
}

// In the repeated hour a window starting at 01:30 starts at the earlier 01:30,
// so the second 01:15 is already inside it.
func TestScheduleModeInTheRepeatedHour(t *testing.T) {
	s := mustSchedule(t, `{"version":1,"timezone":"America/New_York","windows":[
	  {"start":"01:30","end":"02:00","mode":"open"},{"start":"02:00","end":"09:00","mode":"load"},
	  {"start":"09:00","end":"16:00","mode":"focus"},{"start":"16:00","end":"01:30","mode":"load"}],
	  "load":{"max_load5_per_cpu":0.25,"max_swap_used_bytes":8589934592},"grace":"5s","min_wait":"1m",
	  "try_wait":"30s","retry_interval":"1m","watchdog_interval":"10s","retention":"168h","max_attempts":3}`)
	// 2026-11-01 01:15 EDT is 05:15 UTC; 01:15 EST is 06:15 UTC.
	if mode := s.ModeAt(time.Date(2026, 11, 1, 5, 15, 0, 0, time.UTC)); mode != modeLoad {
		t.Errorf("first 01:15 mode %s, want load", mode)
	}
	if mode := s.ModeAt(time.Date(2026, 11, 1, 6, 15, 0, 0, time.UTC)); mode != modeOpen {
		t.Errorf("second 01:15 mode %s, want open", mode)
	}
}

func TestScheduleFocusLookahead(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	if got, want := s.NextFocusStart(kst(t, "10:00")), kst(t, "09:00").AddDate(0, 0, 1); !got.Equal(want) {
		t.Errorf("next focus from 10:00 = %s, want %s", got, want)
	}
	week := 7 * 24 * time.Hour
	if got := s.LongestHeavyRoom(kst(t, "10:00"), kst(t, "10:00").Add(week)); got != 17*time.Hour {
		t.Errorf("KST room = %s, want 17h", got)
	}
	// A gap in progress counts from from: at 20:00 the night has 13h left,
	// and no later night fits before an until of 22:00.
	if got := s.LongestHeavyRoom(kst(t, "20:00"), kst(t, "22:00")); got != 13*time.Hour {
		t.Errorf("room from 20:00 = %s, want 13h", got)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	s = mustSchedule(t, strings.Replace(adrSchedule, "Asia/Seoul", "America/New_York", 1))
	for name, tc := range map[string]struct {
		from, until time.Time
		want        time.Duration
	}{
		// 16:00 EDT on 2026-10-31 to 09:00 EST on 2026-11-01 is 18 real hours.
		"fall-back eve from noon": {time.Date(2026, 10, 31, 12, 0, 0, 0, ny), time.Date(2026, 11, 7, 12, 0, 0, 0, ny), 18 * time.Hour},
		// The fall-back night is already in progress: 17h30m are left.
		"fall-back night in progress": {time.Date(2026, 10, 31, 16, 30, 0, 0, ny), time.Date(2026, 11, 7, 16, 30, 0, 0, ny), 17*time.Hour + 30*time.Minute},
		// A week from 2026-10-20 ends before the fall-back night.
		"week before the fall-back": {time.Date(2026, 10, 20, 12, 0, 0, 0, ny), time.Date(2026, 10, 27, 12, 0, 0, 0, ny), 17 * time.Hour},
		// A wait that reaches the fall-back night sees its 18h.
		"wait reaching the fall-back": {time.Date(2026, 10, 20, 12, 0, 0, 0, ny), time.Date(2026, 11, 1, 0, 0, 0, 0, ny), 18 * time.Hour},
	} {
		if got := s.LongestHeavyRoom(tc.from, tc.until); got != tc.want {
			t.Errorf("%s: room = %s, want %s", name, got, tc.want)
		}
	}
}

// LongestHeavyRoom must equal the largest NextFocusStart(t) - t over the
// non-focus minutes t in [from, until]: exactly what Gate's calendar check can
// ever admit. Checked minute by minute across a daylight-saving fall-back, a
// spring-forward, and a focus window that wraps past midnight.
func TestLongestHeavyRoomMatchesGate(t *testing.T) {
	wrapped := strings.Replace(strings.Replace(adrSchedule,
		`{"start": "09:00", "end": "16:00", "mode": "focus"},
    {"start": "16:00", "end": "02:00", "mode": "load"}`,
		`{"start": "09:00", "end": "16:00", "mode": "load"},
    {"start": "16:00", "end": "02:00", "mode": "focus"}`, 1),
		"Asia/Seoul", "America/New_York", 1)
	if wrapped == strings.Replace(adrSchedule, "Asia/Seoul", "America/New_York", 1) {
		t.Fatal("fixture lacks the windows to swap")
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		schedule    string
		from, until time.Time
	}{
		"KST week":           {adrSchedule, kst(t, "10:00"), kst(t, "10:00").Add(7 * 24 * time.Hour)},
		"NY fall-back":       {strings.Replace(adrSchedule, "Asia/Seoul", "America/New_York", 1), time.Date(2026, 10, 30, 7, 0, 0, 0, ny), time.Date(2026, 11, 2, 7, 0, 0, 0, ny)},
		"NY fall-back night": {strings.Replace(adrSchedule, "Asia/Seoul", "America/New_York", 1), time.Date(2026, 10, 31, 16, 30, 0, 0, ny), time.Date(2026, 11, 1, 2, 0, 0, 0, ny)},
		"NY spring-forward":  {strings.Replace(adrSchedule, "Asia/Seoul", "America/New_York", 1), time.Date(2026, 3, 6, 7, 0, 0, 0, ny), time.Date(2026, 3, 9, 7, 0, 0, 0, ny)},
		"wrapped focus":      {wrapped, time.Date(2026, 10, 30, 7, 0, 0, 0, ny), time.Date(2026, 11, 2, 7, 0, 0, 0, ny)},
	} {
		s := mustSchedule(t, tc.schedule)
		var want time.Duration
		for at := tc.from; !at.After(tc.until); at = at.Add(time.Minute) {
			if s.ModeAt(at) == modeFocus {
				continue
			}
			if room := s.NextFocusStart(at).Sub(at); room > want {
				want = room
			}
		}
		if got := s.LongestHeavyRoom(tc.from, tc.until); got != want {
			t.Errorf("%s: LongestHeavyRoom = %s, Gate admits up to %s", name, got, want)
		}
	}
}

func TestReadScheduleRefusals(t *testing.T) {
	replace := func(old, new string) string {
		if !strings.Contains(adrSchedule, old) {
			t.Fatalf("fixture lacks %q", old)
		}
		return strings.Replace(adrSchedule, old, new, 1)
	}
	for name, tc := range map[string]struct{ data, want string }{
		"unknown field":    {replace(`"version": 1,`, `"version": 1, "extra": true,`), "unknown field"},
		"trailing value":   {adrSchedule + "{}", "one JSON value"},
		"version":          {replace(`"version": 1`, `"version": 2`), "version"},
		"timezone":         {replace("Asia/Seoul", "Mars/Base"), "timezone"},
		"gap":              {replace(`"end": "08:00", "mode": "open"`, `"end": "07:00", "mode": "open"`), "covered 0 times"},
		"overlap":          {replace(`"end": "08:00", "mode": "open"`, `"end": "08:30", "mode": "open"`), "covered 2 times"},
		"no focus":         {replace(`"mode": "focus"`, `"mode": "load"`), "focus window"},
		"closed mode":      {replace(`"mode": "focus"`, `"mode": "closed"`), "open, load or focus"},
		"clock":            {replace(`"start": "02:00"`, `"start": "2:00"`), "HH:MM"},
		"load limit":       {replace(`"max_load5_per_cpu": 0.25`, `"max_load5_per_cpu": 0`), "max_load5_per_cpu"},
		"swap limit":       {replace(`"max_swap_used_bytes": 8589934592`, `"max_swap_used_bytes": 0`), "max_swap_used_bytes"},
		"grace":            {replace(`"grace": "5s"`, `"grace": "2s"`), "grace must be at least"},
		"duration":         {replace(`"retention": "168h"`, `"retention": "0s"`), "retention"},
		"watchdog":         {replace(`"watchdog_interval": "10s"`, `"watchdog_interval": "31s"`), "watchdog_interval"},
		"max attempts":     {replace(`"max_attempts": 3`, `"max_attempts": 0`), "max_attempts"},
		"missing min_wait": {replace(`"min_wait": "1m",`, ``), "min_wait"},
	} {
		if _, err := ReadSchedule(writeSchedule(t, tc.data)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	if _, err := ReadSchedule("schedule.json"); err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("relative path: err = %v", err)
	}
	link := filepath.Join(t.TempDir(), "link.json")
	if err := os.Symlink(writeSchedule(t, adrSchedule), link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSchedule(link); err == nil {
		t.Error("a symlinked schedule was accepted")
	}
	s := mustSchedule(t, adrSchedule)
	if err := s.CheckPolicy(32 * time.Second); err != nil {
		t.Errorf("try_wait 30s within aging 32s: %v", err)
	}
	if err := s.CheckPolicy(31 * time.Second); err == nil {
		t.Error("try_wait 30s accepted with aging 31s")
	}
}

func TestScheduleEffectiveLimit(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	got, err := s.EffectiveLimit(ProfileLimits{Timeout: time.Hour, WaitTimeout: 10 * time.Minute})
	if err != nil || got != time.Hour+10*time.Minute+5*time.Second {
		t.Fatalf("limit = %s %v", got, err)
	}
	if _, err := s.EffectiveLimit(ProfileLimits{WaitTimeout: time.Minute}); err == nil {
		t.Error("a profile without a timeout got a limit")
	}
	if _, err := s.EffectiveLimit(ProfileLimits{Timeout: time.Minute}); err == nil {
		t.Error("a profile without an admission wait_timeout got a limit")
	}
}

// TestScheduleEffectiveLimitOverflow pins that a sum past the largest duration
// is refused instead of wrapping to a negative limit every window admits.
func TestScheduleEffectiveLimitOverflow(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	largest := time.Duration(math.MaxInt64)
	for name, limits := range map[string]ProfileLimits{
		"timeout":      {Timeout: largest, WaitTimeout: time.Minute},
		"wait_timeout": {Timeout: time.Minute, WaitTimeout: largest},
		"grace":        {Timeout: largest / 2, WaitTimeout: largest / 2},
	} {
		got, err := s.EffectiveLimit(limits)
		if !errors.Is(err, ErrLimitOverflow) || got != 0 {
			t.Errorf("%s: limit = %s, %v; want ErrLimitOverflow", name, got, err)
		}
	}
	// The largest representable sum is still a limit.
	got, err := s.EffectiveLimit(ProfileLimits{Timeout: largest - 5*time.Second - time.Minute, WaitTimeout: time.Minute})
	if err != nil || got != largest {
		t.Errorf("largest sum: limit = %s, %v", got, err)
	}
}

func TestSampleHostReadsThisHost(t *testing.T) {
	h := SampleHost()
	if h.Err != nil || h.CPUs < 1 || h.Load5 < 0 || h.SwapUsed < 0 {
		t.Fatalf("host sample %+v", h)
	}
}
