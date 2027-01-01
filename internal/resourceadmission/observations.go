package resourceadmission

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Fixed hourly slots keep a complete preceding day even on busy hosts.
// The drain and lease supervisor are independent writers, with separate
// files serialized by drain.lock (one observer) and state.lock respectively.
const observationHours = 48

type ExcessDetail struct {
	Samples int     `json:"interval_samples"`
	Peak    float64 `json:"peak_interval_cores,omitempty"`
	Longest float64 `json:"longest_excess_seconds,omitempty"`
	Origin
	Step    string  `json:"step"`
	Limit   int     `json:"worker_limit"`
	CPU     float64 `json:"cpu_seconds"`
	Elapsed float64 `json:"elapsed_seconds"`
	Kind    string  `json:"kind"`
}

type UsageTotal struct {
	Samples   int     `json:"interval_samples"`
	Unknown   int     `json:"unclassified_excess_commands"`
	Completed int     `json:"completed"`
	Measured  int     `json:"measured"`
	CPU       float64 `json:"cpu_seconds"`
	Short     int     `json:"burst_excess_commands"`
	Sustained int     `json:"sustained_excess_commands"`
}

type HourUsage struct {
	Runners        map[string]*RunnerTotal `json:"node_runners,omitempty"`
	Signals        []time.Time             `json:"sustained_detected_at,omitempty"`
	Starts         []ShadowStart           `json:"queue_admissions,omitempty"`
	OmittedSignals int                     `json:"omitted_sustained_events,omitempty"`
	OmittedStarts  int                     `json:"omitted_queue_admissions,omitempty"`
	Shadow         *ShadowSummary          `json:"c4_shadow,omitempty"`
	Steps          []StepExcess            `json:"step_excess,omitempty"`
	Omitted        int                     `json:"ungrouped_excess,omitempty"`
	Points         map[int64]CorePoint     `json:"sampled_cores_by_unix_second,omitempty"`
	OverlapSamples int                     `json:"overlap_samples"`
	PeakCombined   float64                 `json:"peak_combined_cores"`
	Queue          UsageTotal              `json:"queue"`
	Interactive    UsageTotal              `json:"interactive"`
	Other          UsageTotal              `json:"other"`
}

func (u *HourUsage) add(r HistoryEntry) {
	u.addTelemetry(r)
	u.Omitted += r.omittedSteps
	for _, step := range r.steps {
		if !addStep(&u.Steps, step, 512) {
			u.Omitted += step.Burst + step.Sustained + step.Unknown + step.CompilerMismatch
		}
	}
	t := &u.Other
	if r.Pool == QueuePool {
		t = &u.Queue
	} else if r.Priority == "interactive" {
		t = &u.Interactive
	}
	t.Completed++
	t.Samples += r.IntervalSamples
	t.Unknown += r.UnknownExcess
	if r.CPUSeconds != nil {
		t.Measured++
		t.CPU += *r.CPUSeconds
	}
	t.Short += r.ShortExcess
	t.Sustained += r.LongExcess
}

// DrainWindow captures the sampled common gate, not a per-job grant.
type DrainWindow struct {
	At         time.Time     `json:"at"`
	Mode       string        `json:"mode"`
	Start      bool          `json:"host_start"`
	Load       float64       `json:"load5"`
	CPUs       int           `json:"cpus"`
	LightLimit float64       `json:"light_limit_per_cpu"`
	HeavyLimit float64       `json:"heavy_limit_per_cpu"`
	FocusHeavy bool          `json:"focus_heavy"`
	NextFocus  time.Time     `json:"next_focus"`
	Grace      time.Duration `json:"grace_ns"`
}

type DrainEvent struct {
	Window    *DrainWindow `json:"-"`
	At        time.Time    `json:"at"`
	Reason    string       `json:"reason"`
	Parent    string       `json:"heavy_request,omitempty"`
	Candidate string       `json:"light_request,omitempty"`
	Path      string       `json:"path,omitempty"`
}

type IdleSample struct {
	Memory   *int      `json:"memory_pressure_level,omitempty"`
	Swap     *uint64   `json:"swap_used_bytes,omitempty"`
	Eligible *int      `json:"eligible_light_estimate,omitempty"`
	After30  *FollowUp `json:"after_30s,omitempty"`
	After60  *FollowUp `json:"after_60s,omitempty"`
	At       time.Time `json:"at"`
	Idle     int       `json:"idle_percent"`
	Load     float64   `json:"load5"`
	Limit    float64   `json:"light_load_limit"`
	Current  string    `json:"current_gate"`
	Shadow   string    `json:"shadow_gate"`
}

type DrainStats struct {
	Windows []DrainWindow  `json:"gate_windows,omitempty"`
	Samples []IdleSample   `json:"samples,omitempty"`
	Reasons map[string]int `json:"event_counts,omitempty"`
	Events  []DrainEvent   `json:"recent_events,omitempty"`
}

type Hour struct {
	Start time.Time   `json:"hour_utc"`
	Usage *HourUsage  `json:"usage,omitempty"`
	Drain *DrainStats `json:"drain,omitempty"`
}

func slot(at time.Time, source string) string {
	return fmt.Sprintf("observation-%s-%02d", source, at.UTC().Unix()/3600%observationHours)
}

func readHour(dir, source string, at time.Time) (Hour, error) {
	hour := at.UTC().Truncate(time.Hour)
	var h Hour
	err := readPrivateData(filepath.Join(dir, slot(at, source)), &h)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !h.Start.Equal(hour)) {
		return Hour{Start: hour}, nil
	}
	return h, err
}

func recordUsage(dir string, r HistoryEntry) error {
	h, err := readHour(dir, "usage", r.EndedAt)
	if err != nil {
		return err
	}
	if h.Usage == nil {
		h.Usage = &HourUsage{}
	}
	h.Usage.add(r)
	byHour := map[time.Time]*Hour{h.Start: &h}
	if r.Pool == QueuePool || r.Priority == "interactive" {
		for at, cpu := range r.points {
			start := time.Unix(at, 0).UTC().Truncate(time.Hour)
			if start.After(h.Start) || h.Start.Sub(start) >= observationHours*time.Hour {
				continue
			}
			dest := byHour[start]
			if dest == nil {
				older, err := readHour(dir, "usage", start)
				if err != nil {
					return err
				}
				if older.Usage == nil {
					older.Usage = &HourUsage{}
				}
				dest = &older
				byHour[start] = dest
			}
			dest.Usage.addPoint(at, r.Pool == QueuePool, cpu)
		}
	}
	for start, row := range byHour {
		if err := writeData(dir, slot(start, "usage"), row); err != nil {
			return err
		}
	}
	return nil
}

// DrainSamples belongs to the single observer holding drain.lock. Keep only
// one hour pending so each flush is one atomic replacement of the existing slot.
type DrainSamples struct {
	pending []IdleSample
}

// Add returns the number of samples lost if a write fails.
func (b *DrainSamples) Add(dir string, sample IdleSample) int {
	dropped := 0
	if len(b.pending) > 0 && !b.pending[0].At.Truncate(time.Hour).Equal(sample.At.Truncate(time.Hour)) {
		dropped = b.Flush(dir)
	}
	b.pending = append(b.pending, sample)
	if len(b.pending) == 6 {
		dropped += b.Flush(dir)
	}
	return dropped
}

func (b *DrainSamples) Flush(dir string) int {
	if len(b.pending) == 0 {
		return 0
	}
	defer func() { clear(b.pending); b.pending = b.pending[:0] }()
	err := updateDrain(dir, b.pending[0].At, func(d *DrainStats) {
		for _, sample := range b.pending {
			d.record(DrainEvent{At: sample.At, Reason: "sample_" + sample.Shadow}, &sample)
		}
	})
	if err != nil {
		return len(b.pending)
	}
	return 0
}

// RecordDrain is called only by the single observer of the locked drain.
func RecordDrain(dir string, event DrainEvent, sample *IdleSample) error {
	return updateDrain(dir, event.At, func(d *DrainStats) { d.record(event, sample) })
}

func updateDrain(dir string, at time.Time, apply func(*DrainStats)) error {
	if err := privateDirectory(dir); err != nil {
		return err
	}
	h, err := readHour(dir, "drain", at)
	if err != nil {
		return err
	}
	if h.Drain == nil {
		h.Drain = &DrainStats{}
	}
	if h.Drain.Reasons == nil {
		h.Drain.Reasons = map[string]int{}
	}
	apply(h.Drain)
	return writeData(dir, slot(at, "drain"), h)
}

func (d *DrainStats) record(event DrainEvent, sample *IdleSample) {
	if event.Window != nil {
		d.Windows = append(d.Windows, *event.Window)
		d.Windows = d.Windows[max(0, len(d.Windows)-360):]
		return
	}
	d.Reasons[event.Reason]++
	if sample != nil {
		d.Samples = append(d.Samples, *sample)
		d.Samples = d.Samples[max(0, len(d.Samples)-800):]
	} else {
		d.Events = append(d.Events, event)
		d.Events = d.Events[max(0, len(d.Events)-64):]
	}
}

func Observations(ctx context.Context, dir string, now time.Time) ([]Hour, error) {
	out := []Hour{}
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 || !owned(info) {
		return nil, errors.New("invalid resource state directory")
	}
	for i := range observationHours {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		at := now.Add(-time.Duration(i) * time.Hour)
		h, err := readHour(dir, "usage", at)
		if err != nil {
			return nil, err
		}
		d, err := readHour(dir, "drain", at)
		if err != nil {
			return nil, err
		}
		h.Drain = d.Drain
		if h.Usage != nil || h.Drain != nil {
			out = append(out, h)
		}
	}
	followUps(out)
	simulateHolds(out)
	return out, nil
}
