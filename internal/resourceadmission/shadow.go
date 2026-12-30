package resourceadmission

import (
	"sort"
	"time"
)

// Counts refer to completed commands, including those beyond the history
// detail cap. Worker fractions exclude unknowns. CPU is for the whole command.
type RunnerTotal struct {
	Commands      int            `json:"commands"`
	Observed      int            `json:"observed_commands"`
	Within        int            `json:"observed_within_limit"`
	Sustained     int            `json:"sustained_worker_excess"`
	CPU           int            `json:"sustained_command_cpu_excess"`
	Outside       int            `json:"commands_with_outside_workers"`
	Unknown       map[string]int `json:"unknown_reasons,omitempty"`
	WithinRate    *float64       `json:"observed_within_limit_fraction,omitempty"`
	SustainedRate *float64       `json:"sustained_worker_excess_fraction,omitempty"`
}

func (t *RunnerTotal) count(n NodeObservation) {
	t.Commands++
	if n.CPUSustained {
		t.CPU++
	}
	if n.Outside > 0 {
		t.Outside++
	}
	if n.WorkerCheck == "unknown" {
		if t.Unknown == nil {
			t.Unknown = map[string]int{}
		}
		t.Unknown[n.Missing]++
		return
	}
	t.Observed++
	if n.WorkerCheck == "observed_within_limit" {
		t.Within++
	}
	if n.WorkerSustained {
		t.Sustained++
	}
}

func (s *intervalStats) mark(at time.Time) {
	if len(s.marks) > 0 && s.marks[len(s.marks)-1].Equal(at) {
		return
	}
	if len(s.marks) < 64 {
		s.marks = append(s.marks, at.UTC())
	} else {
		s.dropped++
	}
}

type ShadowStart struct {
	At    time.Time `json:"at"`
	Class string    `json:"class"`
}

func (u *HourUsage) addTelemetry(r HistoryEntry) {
	for name, v := range r.runners {
		if u.Runners == nil {
			u.Runners = map[string]*RunnerTotal{}
		}
		if u.Runners[name] == nil {
			u.Runners[name] = &RunnerTotal{}
		}
		t := u.Runners[name]
		t.Commands += v.Commands
		t.Observed += v.Observed
		t.Within += v.Within
		t.Sustained += v.Sustained
		t.CPU += v.CPU
		t.Outside += v.Outside
		for reason, n := range v.Unknown {
			if t.Unknown == nil {
				t.Unknown = map[string]int{}
			}
			t.Unknown[reason] += n
		}
	}
	u.OmittedSignals += r.droppedSignals
	for _, at := range r.signals {
		if len(u.Signals) < 512 {
			u.Signals = append(u.Signals, at)
		} else {
			u.OmittedSignals++
		}
	}
	if r.Pool == QueuePool && !r.StartedAt.IsZero() {
		if len(u.Starts) < 1024 {
			u.Starts = append(u.Starts, ShadowStart{r.StartedAt, r.Class})
		} else {
			u.OmittedStarts++
		}
	}
}

// Counterfactual only. Each observed two-second exceedance opens one
// 30-second window. Merge overlapping windows before replaying starts.
// Count completed queue leases exactly once, grouped by completion hour.
// These are first-order delays, not predictions of rescheduling cascades.
const shadowHold = 30 * time.Second

type ShadowDelay struct {
	Starts  int     `json:"starts"`
	Blocked int     `json:"would_hold"`
	Seconds float64 `json:"added_wait_seconds"`
	Max     float64 `json:"max_added_wait_seconds"`
}

type HostPoint struct {
	At     time.Time `json:"at"`
	Idle   int       `json:"idle_percent"`
	Load   float64   `json:"load5"`
	Memory *int      `json:"memory_pressure_level,omitempty"`
	Swap   *uint64   `json:"swap_used_bytes,omitempty"`
}

type Recovery struct {
	At       time.Time  `json:"detected_at"`
	Baseline *HostPoint `json:"baseline,omitempty"`
	After30  *HostPoint `json:"after_30s,omitempty"`
	After60  *HostPoint `json:"after_60s,omitempty"`
}

type ShadowSummary struct {
	Seconds  int         `json:"hold_seconds"`
	Light    ShadowDelay `json:"light"`
	Heavy    ShadowDelay `json:"heavy"`
	Recovery []Recovery  `json:"host_samples,omitempty"`
}

func nearest(points []HostPoint, at time.Time) *HostPoint {
	i := sort.Search(len(points), func(i int) bool { return !points[i].At.Before(at) })
	if i > 0 && (i == len(points) || at.Sub(points[i-1].At) < points[i].At.Sub(at)) {
		i--
	}
	if i == len(points) || points[i].At.Sub(at).Abs() > 3*time.Second {
		return nil
	}
	return &points[i]
}

func simulateHolds(hours []Hour) {
	var signals []time.Time
	var points []HostPoint
	for _, h := range hours {
		if h.Usage != nil {
			signals = append(signals, h.Usage.Signals...)
		}
		if h.Drain != nil {
			for _, p := range h.Drain.Samples {
				if p.Current != "" && p.Current != "unknown" && p.Idle >= 0 && p.Idle <= 100 {
					points = append(points, HostPoint{p.At, p.Idle, p.Load, p.Memory, p.Swap})
				}
			}
		}
	}
	sort.Slice(points, func(i, j int) bool { return points[i].At.Before(points[j].At) })
	sort.Slice(signals, func(i, j int) bool { return signals[i].Before(signals[j]) })
	type window struct{ from, until time.Time }
	var windows []window
	for _, at := range signals {
		if len(windows) > 0 && !windows[len(windows)-1].until.Before(at) {
			windows[len(windows)-1].until = at.Add(shadowHold)
		} else {
			windows = append(windows, window{at, at.Add(shadowHold)})
		}
	}
	for _, h := range hours {
		u := h.Usage
		if u == nil {
			continue
		}
		for _, r := range u.Runners {
			if r != nil && r.Observed > 0 {
				within, sustained := float64(r.Within)/float64(r.Observed), float64(r.Sustained)/float64(r.Observed)
				r.WithinRate, r.SustainedRate = &within, &sustained
			}
		}
		if len(u.Signals)+len(u.Starts) == 0 {
			continue
		}
		m := &ShadowSummary{Seconds: int(shadowHold / time.Second)}
		u.Shadow = m
		for _, at := range u.Signals {
			m.Recovery = append(m.Recovery, Recovery{at, nearest(points, at), nearest(points, at.Add(30*time.Second)), nearest(points, at.Add(time.Minute))})
		}
		for _, q := range u.Starts {
			d := &m.Heavy
			if q.Class == "light" {
				d = &m.Light
			} else if q.Class != "heavy" {
				continue
			}
			d.Starts++
			i := sort.Search(len(windows), func(i int) bool { return windows[i].until.After(q.At) })
			if i == len(windows) || windows[i].from.After(q.At) {
				continue
			}
			delay := windows[i].until.Sub(q.At).Seconds()
			d.Blocked++
			d.Seconds += delay
			d.Max = max(d.Max, delay)
		}
	}
}
