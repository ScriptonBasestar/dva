package cirun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"runtime"
	"slices"
	"sync"
	"time"
	_ "time/tzdata" // window times must not depend on the host's zoneinfo.

	"github.com/ScriptonBasestar/dva/internal/procgroup"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// ScheduleEnv names the schedule file when --schedule is not given.
const ScheduleEnv = "DVA_CI_SCHEDULE"

// minScheduleGrace is the stop grace a run needs after its limit: the process
// group termination grace, the step WaitDelay and the lease release.
const minScheduleGrace = procgroup.TerminateGrace + 2*time.Second

// Schedule is the host's queue window file (devenv ADR-0013). It is separate
// from the resource policy, which every admission reads with
// DisallowUnknownFields, so widening it would break older binaries. The
// synchronous `dva ci --queue --wait` and the asynchronous drain read the same
// file through ReadSchedule and decide through the same Gate.
type Schedule struct {
	Version           int              `json:"version"`
	Timezone          string           `json:"timezone"`
	Windows           []ScheduleWindow `json:"windows"`
	Load              ScheduleLoad     `json:"load"`
	Grace             string           `json:"grace"`
	MinWait           string           `json:"min_wait"`
	TryWait           string           `json:"try_wait"`
	RetryInterval     string           `json:"retry_interval"`
	WatchdogInterval  string           `json:"watchdog_interval"`
	Retention         string           `json:"retention"`
	MaxAttempts       int              `json:"max_attempts"`
	FocusHeavyWorkers int              `json:"focus_heavy_workers,omitempty"`
	asyncDrain        bool

	location  *time.Location
	grace     time.Duration
	tryWait   time.Duration
	retry     time.Duration
	retention time.Duration
	minWait   time.Duration
	watchdog  time.Duration
	windows   []window
}

// MinWaitPeriod is the parsed min_wait: the shortest admission wait limit W
// the drain gives a request.
func (s *Schedule) MinWaitPeriod() time.Duration { return s.minWait }

// WatchdogPeriod is the parsed watchdog_interval: how often the drain reads
// the wall clock while a heavy run holds its lease.
func (s *Schedule) WatchdogPeriod() time.Duration { return s.watchdog }

// RetentionPeriod is the parsed retention: how long a finished request record
// stays before a drain purges it.
func (s *Schedule) RetentionPeriod() time.Duration { return s.retention }

// TryWaitPeriod is the parsed try_wait: the deadline of one drain admission
// attempt outside an open window.
func (s *Schedule) TryWaitPeriod() time.Duration { return s.tryWait }

// RetryPeriod is the parsed retry_interval: the wall-clock pause between two
// drain admission attempts outside an open window.
func (s *Schedule) RetryPeriod() time.Duration { return s.retry }

// ScheduleWindow is one wall-clock window. Start is inclusive, end exclusive;
// an end at or before the start continues into the next day.
type ScheduleWindow struct {
	Start string `json:"start"`
	End   string `json:"end"`
	Mode  string `json:"mode"`
}

// ScheduleLoad holds the start conditions. MaxLoad5PerCPU applies in load
// windows only. The swap ceiling applies in every window except for
// verified idle heavy work and explicitly enabled pressure recovery. Heavy
// recovery also needs a drain's proof that the host stopped swapping out.
type ScheduleLoad struct {
	MaxWarningLightSwapBytes   *int64   `json:"max_warning_light_swap_bytes,omitempty"`
	MaxLoad5PerCPU             float64  `json:"max_load5_per_cpu"`
	MaxLightLoad5PerCPU        *float64 `json:"max_light_load5_per_cpu,omitempty"`
	MaxSwapUsedBytes           int64    `json:"max_swap_used_bytes"`
	AllowLightPressureRecovery bool     `json:"allow_light_pressure_recovery,omitempty"`
	AllowHeavySwapRecovery     bool     `json:"allow_heavy_swap_recovery,omitempty"`
}

// Window modes. focus holds heavy work only; other work still starts there.
const (
	modeOpen  = "open"
	modeLoad  = "load"
	modeFocus = "focus"
)

type window struct {
	start, end int // minutes after midnight; end <= start wraps
	mode       string
}

// ReadSchedule applies the resource policy file checks (absolute path, no
// symlink, regular current-user-owned file of at most 64KiB) and validates
// every field, including the ones only the drain uses, so both readers accept
// exactly the same files.
func ReadSchedule(path string) (*Schedule, error) {
	data, err := resourceadmission.ReadHostFile(path, "ci schedule")
	if err != nil {
		return nil, err
	}
	var s Schedule
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&s); err != nil {
		return nil, fmt.Errorf("invalid ci schedule: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, errors.New("ci schedule must contain one JSON value")
	}
	var fields struct {
		Load map[string]json.RawMessage `json:"load"`
	}
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, fmt.Errorf("invalid ci schedule: %w", err)
	}
	if value, ok := fields.Load["max_light_load5_per_cpu"]; ok && bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
		return nil, errors.New("invalid ci schedule: load.max_light_load5_per_cpu must be a number")
	}
	if _, ok := fields.Load["max_warning_light_swap_bytes"]; ok && s.Load.MaxWarningLightSwapBytes == nil {
		return nil, errors.New("load.max_warning_light_swap_bytes must be an integer")
	}
	if err := s.validate(); err != nil {
		return nil, fmt.Errorf("invalid ci schedule: %w", err)
	}
	return &s, nil
}

func (s *Schedule) validate() error {
	if s.FocusHeavyWorkers < 0 || s.FocusHeavyWorkers > 64 {
		return errors.New("focus_heavy_workers must be between 0 and 64")
	}
	if s.Version != 1 {
		return fmt.Errorf("version must be 1, not %d", s.Version)
	}
	if s.Timezone == "" {
		return errors.New("timezone is required")
	}
	loc, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return fmt.Errorf("timezone: %w", err)
	}
	s.location = loc
	if len(s.Windows) == 0 {
		return errors.New("windows are required")
	}
	covered := make([]int, 24*60)
	focus := false
	s.windows = nil
	for i, w := range s.Windows {
		start, err := parseClock(w.Start)
		if err != nil {
			return fmt.Errorf("windows[%d].start: %w", i, err)
		}
		end, err := parseClock(w.End)
		if err != nil {
			return fmt.Errorf("windows[%d].end: %w", i, err)
		}
		switch w.Mode {
		case modeOpen, modeLoad:
		case modeFocus:
			focus = true
		default:
			return fmt.Errorf("windows[%d].mode must be open, load or focus", i)
		}
		for m := start; ; m = (m + 1) % len(covered) {
			covered[m]++
			if (m+1)%len(covered) == end {
				break
			}
		}
		s.windows = append(s.windows, window{start: start, end: end, mode: w.Mode})
	}
	for m, n := range covered {
		if n != 1 {
			return fmt.Errorf("windows must cover the day exactly once: %02d:%02d is covered %d times", m/60, m%60, n)
		}
	}
	if !focus {
		return errors.New("windows need at least one focus window")
	}
	if !(s.Load.MaxLoad5PerCPU > 0) {
		return errors.New("load.max_load5_per_cpu must be positive")
	}
	if s.Load.MaxLightLoad5PerCPU != nil && !(*s.Load.MaxLightLoad5PerCPU >= s.Load.MaxLoad5PerCPU) {
		return errors.New("load.max_light_load5_per_cpu must be at least max_load5_per_cpu")
	}
	if maxSwap := s.Load.MaxWarningLightSwapBytes; maxSwap != nil && (!s.Load.AllowLightPressureRecovery || *maxSwap <= s.Load.MaxSwapUsedBytes) {
		return errors.New("load.max_warning_light_swap_bytes requires allow_light_pressure_recovery and must exceed max_swap_used_bytes")
	}
	if s.Load.AllowHeavySwapRecovery && !s.Load.AllowLightPressureRecovery {
		return errors.New("load.allow_heavy_swap_recovery requires allow_light_pressure_recovery")
	}
	if s.Load.MaxSwapUsedBytes <= 0 {
		return errors.New("load.max_swap_used_bytes must be positive")
	}
	durations := map[string]*time.Duration{}
	for name, value := range map[string]string{"grace": s.Grace, "min_wait": s.MinWait, "try_wait": s.TryWait, "retry_interval": s.RetryInterval, "watchdog_interval": s.WatchdogInterval, "retention": s.Retention} {
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 {
			return fmt.Errorf("%s must be a positive duration", name)
		}
		durations[name] = &d
	}
	s.grace, s.tryWait, s.retry, s.retention = *durations["grace"], *durations["try_wait"], *durations["retry_interval"], *durations["retention"]
	s.minWait, s.watchdog = *durations["min_wait"], *durations["watchdog_interval"]
	if s.grace < minScheduleGrace {
		return fmt.Errorf("grace must be at least %s", minScheduleGrace)
	}
	if *durations["watchdog_interval"] > 30*time.Second {
		return errors.New("watchdog_interval must be at most 30s")
	}
	if s.MaxAttempts < 1 {
		return errors.New("max_attempts must be at least 1")
	}
	return nil
}

// CheckPolicy validates the fields that depend on the resource policy.
func (s *Schedule) CheckPolicy(agingInterval time.Duration) error {
	if s.tryWait > agingInterval-2*time.Second {
		return fmt.Errorf("ci schedule try_wait %s exceeds the policy aging_interval %s minus 2s", s.tryWait, agingInterval)
	}
	return nil
}

func parseClock(v string) (int, error) {
	t, err := time.Parse("15:04", v)
	if err != nil || len(v) != 5 {
		return 0, fmt.Errorf("%q is not HH:MM", v)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// wallInstant is the instant of wall clock minute on the calendar day of day in
// loc. A repeated wall time is its earlier instant; a skipped one is the end of
// the skipped interval.
func wallInstant(day time.Time, minute int, loc *time.Location) time.Time {
	y, m, d := day.In(loc).Date()
	t := time.Date(y, m, d, minute/60, minute%60, 0, 0, loc)
	_, offT := t.Zone()
	_, offPrev := t.Add(-24 * time.Hour).Zone()
	delta := time.Duration(offT-offPrev) * time.Second
	if delta < 0 {
		earlier := t.Add(delta)
		if ey, em, ed := earlier.Date(); ey == y && em == m && ed == d && earlier.Hour()*60+earlier.Minute() == minute {
			return earlier
		}
	}
	if t.Hour()*60+t.Minute() != minute {
		// The zone in force a day earlier ends at the gap. A zone with no
		// further transition has a zero end; time.Date's normalized instant is
		// the only answer left then.
		if _, end := t.Add(-24 * time.Hour).ZoneBounds(); !end.IsZero() {
			return end
		}
	}
	return t
}

// HostSample is the host state a start condition reads. Err set means the
// state could not be read, which never satisfies a condition.
type HostSample struct {
	idleMode       string
	stableWarning  bool
	stableSwap     bool
	Load5          float64
	CPUs           int
	SwapUsed       int64
	pressureReason func() string
	Err            error
}

// SampleHost reads the 5-minute load average and swap use.
func SampleHost() HostSample {
	load5, swap, err := readHostLoad()
	// Probe heavy work and opted-in light recovery on demand. All candidates
	// evaluated against this snapshot see the same pressure decision.
	return HostSample{Load5: load5, CPUs: runtime.NumCPU(), SwapUsed: swap, Err: err,
		pressureReason: sync.OnceValue(func() string {
			reason, _ := devicePressure(context.Background())
			return reason
		}),
	}
}

// GateDecision says whether a queued request may start now. When it may not,
// Reason names the condition and the request waits within its --wait budget.
type GateDecision struct {
	preclaimHold string
	Start        bool   `json:"start"`
	Mode         string `json:"mode"`
	Reason       string `json:"reason,omitempty"`
}

func (l ScheduleLoad) lightLimit() float64 {
	if l.MaxLightLoad5PerCPU != nil {
		return *l.MaxLightLoad5PerCPU
	}
	return l.MaxLoad5PerCPU
}

// Gate applies the ordinary thresholds without a candidate's execution
// timeout and core declaration. Only drain can use those for a CPU exemption.
func (s *Schedule) Gate(now time.Time, heavy bool, limit time.Duration, host HostSample) GateDecision {
	return s.gate(now, heavy, limit, host, false)
}

// EstimateGate applies a candidate's declared bounds to a read-only window query.
func (s *Schedule) EstimateGate(now time.Time, estimate RequestEstimate, host HostSample) (GateDecision, time.Duration, error) {
	if estimate.Class != "light" && estimate.Class != "heavy" {
		return GateDecision{}, 0, errors.New("unknown admission class")
	}
	limits, err := estimateLimits(estimate)
	if err != nil {
		return GateDecision{}, 0, err
	}
	limit, err := s.EffectiveLimit(limits)
	if err != nil {
		return GateDecision{}, 0, err
	}
	return s.gate(now, estimate.Class == "heavy", limit, host, limits.shortLight), limit, nil
}

func (s *Schedule) gate(now time.Time, heavy bool, limit time.Duration, host HostSample, shortLight bool) GateDecision {
	mode := s.ModeAt(now)
	d := GateDecision{Mode: mode}
	if heavy && mode == modeFocus && (!s.asyncDrain || s.FocusHeavyWorkers == 0) {
		d.preclaimHold = holdFocus
		d.Reason = focusHoldReason
		return d
	}
	if heavy && !s.focusAdmission(mode) {
		next := s.NextFocusStart(now)
		if now.Add(limit).After(next) {
			d.preclaimHold = holdFocusBoundary
			d.Reason = fmt.Sprintf("now + effective limit %s reaches the focus window at %s", limit, next.In(s.location).Format("2006-01-02 15:04 MST"))
			return d
		}
	}
	if host.Err != nil {
		d.Reason = "host load unreadable: " + host.Err.Error()
		return d
	}
	if host.CPUs < 1 || host.SwapUsed < 0 || host.Load5 < 0 || math.IsNaN(host.Load5) || math.IsInf(host.Load5, 0) {
		d.Reason = "host load unreadable: invalid sample"
		return d
	}
	// Only candidateHost sets idleMode after fresh idle, pressure, swap
	// and swapout checks. Ordinary queue queries never carry that proof.
	cappedIdle := heavy && s.asyncDrain && host.idleMode == mode && s.FocusHeavyWorkers > 0 && s.FocusHeavyWorkers <= 2 &&
		host.pressureReason != nil
	// Only a drain's calmWindow sets stableSwap. The balance is then residue
	// of earlier pressure, and the checks below still judge the present.
	calmSwap := heavy && host.stableSwap && s.calmCandidate(host)
	if host.SwapUsed >= s.Load.MaxSwapUsedBytes && !cappedIdle && !calmSwap {
		if heavy || !s.Load.AllowLightPressureRecovery || host.pressureReason == nil {
			d.preclaimHold = holdSwap
			d.Reason = fmt.Sprintf("swap used %d bytes is not below %d", host.SwapUsed, s.Load.MaxSwapUsedBytes)
			return d
		}
		if reason := host.pressureReason(); reason != "" && (!host.stableWarning || !s.warningCandidate(host)) {
			d.preclaimHold = holdPressure
			d.Reason = "swap at or above limit: " + reason
			return d
		}
	}
	if heavy && host.pressureReason != nil && pressureSupported() {
		if reason := host.pressureReason(); reason != "" {
			d.preclaimHold = holdPressure
			d.Reason = "heavy device pressure: " + reason
			return d
		}
	}
	if mode == modeLoad || (heavy && s.focusAdmission(mode)) {
		perCPU := host.Load5 / float64(host.CPUs)
		limit := s.Load.MaxLoad5PerCPU
		if !heavy {
			limit = s.Load.lightLimit()
		}
		if perCPU >= limit && !cappedIdle {
			if s.asyncDrain && !heavy && shortLight && host.SwapUsed < s.Load.MaxSwapUsedBytes {
				if host.pressureReason == nil {
					d.Reason = "host load unreadable: pressure probe unavailable"
					return d
				}
				if reason := host.pressureReason(); reason != "" {
					d.preclaimHold = holdPressure
					d.Reason = "light device pressure: " + reason
					return d
				}
				d.Start = true
				return d
			}
			d.preclaimHold = holdCPULoad
			d.Reason = fmt.Sprintf("5-minute load per CPU %.3f is not below %.3f", perCPU, limit)
			return d
		}
	}
	d.Start = true
	return d
}

// ModeAt returns the mode of the window containing now.
func (s *Schedule) ModeAt(now time.Time) string {
	for back := 1; back >= 0; back-- {
		day := now.In(s.location).AddDate(0, 0, -back)
		for _, w := range s.windows {
			start := wallInstant(day, w.start, s.location)
			endDay := day
			if w.end <= w.start {
				endDay = day.AddDate(0, 0, 1)
			}
			end := wallInstant(endDay, w.end, s.location)
			if !now.Before(start) && now.Before(end) {
				return w.mode
			}
		}
	}
	// Unreachable for a validated schedule except inside a skipped wall-clock
	// interval; treat it as focus so heavy work is held.
	return modeFocus
}

// NextFocusStart is the first focus window start after now. Windows repeat
// daily, so seven days ahead always holds one; the zero time means the schedule
// has no focus window, which ReadSchedule refuses.
func (s *Schedule) NextFocusStart(now time.Time) time.Time {
	var next time.Time
	for ahead := 0; ahead <= 7; ahead++ {
		day := now.In(s.location).AddDate(0, 0, ahead)
		for _, w := range s.windows {
			if w.mode != modeFocus {
				continue
			}
			start := wallInstant(day, w.start, s.location)
			if start.After(now) && (next.IsZero() || start.Before(next)) {
				next = start
			}
		}
	}
	return next
}

// LongestHeavyRoom is the largest effective limit that Gate's calendar check
// admits at some start in [from, until]: the longest time from a non-focus
// instant t in that range to the next focus start. Within one non-focus gap
// the earliest admissible start has the most room, so a gap already in
// progress counts from from. Times are real time, so a daylight-saving change
// lengthens or shortens a gap, and adjacent focus windows form one period. A
// heavy limit above this value cannot start before until.
func (s *Schedule) LongestHeavyRoom(from, until time.Time) time.Duration {
	if until.Before(from) {
		until = from
	}
	type period struct{ start, end time.Time }
	var focus []period
	days := int(until.Sub(from) / (24 * time.Hour))
	for ahead := -1; ahead <= days+8; ahead++ {
		day := from.In(s.location).AddDate(0, 0, ahead)
		for _, w := range s.windows {
			if w.mode != modeFocus {
				continue
			}
			endDay := day
			if w.end <= w.start {
				endDay = day.AddDate(0, 0, 1)
			}
			focus = append(focus, period{wallInstant(day, w.start, s.location), wallInstant(endDay, w.end, s.location)})
		}
	}
	slices.SortFunc(focus, func(a, b period) int { return a.start.Compare(b.start) })
	merged := focus[:0]
	for _, p := range focus {
		if n := len(merged); n > 0 && !p.start.After(merged[n-1].end) {
			if p.end.After(merged[n-1].end) {
				merged[n-1].end = p.end
			}
			continue
		}
		merged = append(merged, p)
	}
	var longest time.Duration
	for i := 0; i+1 < len(merged); i++ {
		start, next := merged[i].end, merged[i+1].start
		if start.Before(from) {
			start = from
		}
		if start.After(until) || !start.Before(next) {
			continue
		}
		if room := next.Sub(start); room > longest {
			longest = room
		}
	}
	return longest
}

// EffectiveLimit is admission wait_timeout + profile timeout + schedule grace.
// A profile without a declared timeout or admission has no limit and is refused.
// A sum beyond the largest time.Duration is refused with ErrLimitOverflow
// rather than wrapping to a negative limit that every window would admit;
// callers report it as a configuration or argument error (exit 2).
func (s *Schedule) EffectiveLimit(profile ProfileLimits) (time.Duration, error) {
	if profile.Timeout <= 0 {
		return 0, errors.New("the queue needs a declared profile timeout to compute the effective limit")
	}
	if profile.WaitTimeout <= 0 {
		return 0, errors.New("the queue needs a declared admission wait_timeout to compute the effective limit")
	}
	limit, ok := addDurations(profile.WaitTimeout, profile.Timeout, s.grace)
	if !ok {
		return 0, fmt.Errorf("%w: wait_timeout %s + timeout %s + grace %s", ErrLimitOverflow, profile.WaitTimeout, profile.Timeout, s.grace)
	}
	return limit, nil
}

// ErrLimitOverflow is an effective limit whose terms add up past the largest
// time.Duration.
var ErrLimitOverflow = errors.New("the effective limit overflows the largest duration")

// addDurations sums non-negative durations, reporting false when the sum
// exceeds math.MaxInt64 nanoseconds.
func addDurations(terms ...time.Duration) (time.Duration, bool) {
	var sum time.Duration
	for _, d := range terms {
		if d < 0 || sum > time.Duration(math.MaxInt64)-d {
			return 0, false
		}
		sum += d
	}
	return sum, true
}

// ProfileLimits are the declared durations of a queued profile.
type ProfileLimits struct {
	Timeout, WaitTimeout time.Duration
	shortLight           bool
}

// ForAsyncDrain returns a copy configured for the asynchronous queue's focus policy.
func (s *Schedule) ForAsyncDrain() *Schedule {
	copy := *s
	copy.asyncDrain = true
	return &copy
}

func (s *Schedule) focusAdmission(mode string) bool {
	return mode == modeFocus && s.asyncDrain && s.FocusHeavyWorkers > 0
}
