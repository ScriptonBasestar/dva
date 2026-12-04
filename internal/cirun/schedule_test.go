//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// adrSchedule is the devenv ADR-0013 schedule: open 02–08, load 08–09 and
// 16–02, focus 09–16 (KST).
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

func writeSchedule(t *testing.T, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "schedule.json")
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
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
	if got := s.LongestNonFocusSpan(kst(t, "10:00")); got != 17*time.Hour {
		t.Errorf("longest non-focus span = %s, want 17h", got)
	}
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// 16:00 EDT on 2026-10-31 to 09:00 EST on 2026-11-01 is 18 real hours.
	s = mustSchedule(t, strings.Replace(adrSchedule, "Asia/Seoul", "America/New_York", 1))
	if got := s.LongestNonFocusSpan(time.Date(2026, 10, 31, 12, 0, 0, 0, ny)); got != 18*time.Hour {
		t.Errorf("fall-back span = %s, want 18h", got)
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

func TestSampleHostReadsThisHost(t *testing.T) {
	h := SampleHost()
	if h.Err != nil || h.CPUs < 1 || h.Load5 < 0 || h.SwapUsed < 0 {
		t.Fatalf("host sample %+v", h)
	}
}
