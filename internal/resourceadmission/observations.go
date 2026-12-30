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
	Queue       UsageTotal `json:"queue"`
	Interactive UsageTotal `json:"interactive"`
	Other       UsageTotal `json:"other"`
}

func (u *HourUsage) add(r HistoryEntry) {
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

type DrainEvent struct {
	At        time.Time `json:"at"`
	Reason    string    `json:"reason"`
	Parent    string    `json:"heavy_request,omitempty"`
	Candidate string    `json:"light_request,omitempty"`
	Path      string    `json:"path,omitempty"`
}

type IdleSample struct {
	At      time.Time `json:"at"`
	Idle    int       `json:"idle_percent"`
	Load    float64   `json:"load5"`
	Limit   float64   `json:"light_load_limit"`
	Current string    `json:"current_gate"`
	Shadow  string    `json:"shadow_gate"`
}

type DrainStats struct {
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
	return writeData(dir, slot(r.EndedAt, "usage"), h)
}

// RecordDrain is called only by the single observer of the locked drain.
func RecordDrain(dir string, event DrainEvent, sample *IdleSample) error {
	if err := privateDirectory(dir); err != nil {
		return err
	}
	h, err := readHour(dir, "drain", event.At)
	if err != nil {
		return err
	}
	if h.Drain == nil {
		h.Drain = &DrainStats{}
	}
	d := h.Drain
	if d.Reasons == nil {
		d.Reasons = map[string]int{}
	}
	d.Reasons[event.Reason]++
	if sample != nil {
		d.Samples = append(d.Samples, *sample)
		d.Samples = d.Samples[max(0, len(d.Samples)-800):]
	} else {
		d.Events = append(d.Events, event)
		d.Events = d.Events[max(0, len(d.Events)-64):]
	}
	return writeData(dir, slot(event.At, "drain"), h)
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
	return out, nil
}
