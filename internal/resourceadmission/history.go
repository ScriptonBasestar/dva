package resourceadmission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
)

const historyLimit = 128

type Origin struct {
	RepositoryID string `json:"repository_local_id,omitempty"`
	Repository   string `json:"repository,omitempty"`
	Profile      string `json:"profile,omitempty"`
	Actor        string `json:"actor,omitempty"`
	Route        string `json:"route,omitempty"`
}

func (o Origin) safe() Origin {
	label := func(s string) string {
		if len(s) > 128 || strings.IndexFunc(s, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_.-@", r)
		}) >= 0 {
			return ""
		}
		return s
	}
	return Origin{RepositoryID: label(o.RepositoryID), Repository: label(o.Repository), Profile: label(o.Profile), Actor: label(o.Actor), Route: label(o.Route)}
}

// CommandUsage groups commands by their actual execution origin and
// per-command budget, including stages borrowing another profile's lease.
type CommandUsage struct {
	Origin
	WorkerLimit int     `json:"worker_limit,omitempty"`
	Commands    int     `json:"commands"`
	CPUSeconds  float64 `json:"cpu_seconds"`
	Excess      bool    `json:"observed_excess,omitempty"`
}
type HistoryEntry struct {
	signals          []time.Time
	droppedSignals   int
	runners          map[string]*RunnerTotal
	Nodes            []NodeObservation     `json:"node_processes,omitempty"`
	OmittedNodes     int                   `json:"omitted_node_steps,omitempty"`
	Compilers        []CompilerObservation `json:"go_compilers,omitempty"`
	OmittedCompilers int                   `json:"omitted_compiler_steps,omitempty"`
	points           map[int64]float64
	steps            []StepExcess
	omittedSteps     int
	IntervalSamples  int            `json:"interval_samples"`
	UnknownExcess    int            `json:"unclassified_excess,omitempty"`
	ExcessDetails    []ExcessDetail `json:"excess_details,omitempty"`
	ShortExcess      int            `json:"burst_excess,omitempty"`
	LongExcess       int            `json:"sustained_excess,omitempty"`
	Usage            []CommandUsage `json:"command_usage,omitempty"`
	Omitted          int            `json:"ungrouped_commands,omitempty"`
	ID               string         `json:"id"`
	Class            string         `json:"class"`
	Priority         string         `json:"priority"`
	Pool             string         `json:"pool,omitempty"`
	Origin
	ReservedCores  int       `json:"reserved_cores,omitempty"`
	WorkerLimit    int       `json:"worker_limit,omitempty"`
	QueuedAt       time.Time `json:"queued_at"`
	StartedAt      time.Time `json:"started_at"`
	EndedAt        time.Time `json:"ended_at"`
	WaitedCommands int       `json:"waited_commands"`
	CPUSeconds     *float64  `json:"cpu_seconds,omitempty"`
	AverageCores   *float64  `json:"average_cores,omitempty"`
	WorkerSignal   string    `json:"worker_signal"`
}

type leaseObservation struct {
	signals                        []time.Time
	droppedSignals                 int
	runners                        map[string]*RunnerTotal
	nodes                          []NodeObservation
	omittedNodes                   int
	compilers                      []CompilerObservation
	points                         map[int64]float64
	steps                          []StepExcess
	omittedSteps, omittedCompilers int
	unknown, samples               int
	details                        []ExcessDetail
	short, long                    int
	mu                             sync.Mutex
	claim                          entry
	start                          time.Time
	cpu                            time.Duration
	waited                         int
	over                           bool
	usage                          []CommandUsage
	omitted                        int
}

func (l *Lease) recordCommand(cpu, elapsed time.Duration, origin Origin, limit int, step string, stats intervalStats) {
	o := &l.observation
	o.mu.Lock()
	defer o.mu.Unlock()
	o.waited++
	o.cpu += cpu
	if origin == (Origin{}) {
		origin = o.claim.Origin
	} else {
		origin = origin.safe()
	}
	if cap := o.claim.WorkerLimit; limit < 1 || (cap > 0 && cap < limit) {
		limit = cap
	}
	o.samples += stats.samples
	excess := stats.longest > 0 || limit > 0 && elapsed > 0 && cpu.Seconds()/elapsed.Seconds() > float64(limit)
	o.over = o.over || excess
	name := (Origin{Profile: step}).safe().Profile
	if name == "" {
		name = "unknown"
	}
	kind := ""
	if excess {
		kind = "unknown"
		switch {
		case stats.longest >= 2*time.Second:
			kind = "sustained"
			o.long++
		case stats.longest > 0 || elapsed < 2*time.Second:
			kind = "burst"
			o.short++
		default:
			o.unknown++
		}
		if len(o.details) < 16 {

			o.details = append(o.details, ExcessDetail{Samples: stats.samples, Peak: stats.peak, Longest: stats.longest.Seconds(), Origin: origin, Step: name, Limit: limit, CPU: cpu.Seconds(), Elapsed: elapsed.Seconds(), Kind: kind})
		}
	}
	o.droppedSignals += stats.dropped
	for _, at := range stats.marks {
		if len(o.signals) < 256 {
			o.signals = append(o.signals, at)
		} else {
			o.droppedSignals++
		}
	}
	if n := stats.nodeResult(kind); n.Samples > 0 || n.Runner != "" {
		if o.runners == nil {
			o.runners = map[string]*RunnerTotal{}
		}
		key := n.Runner
		if key == "" {
			key = "unknown"
		}
		if o.runners[key] == nil {
			o.runners[key] = &RunnerTotal{}
		}
		o.runners[key].count(n)
		n.Step, n.Origin = name, origin
		if len(o.nodes) < 16 {
			o.nodes = append(o.nodes, n)
		} else {
			o.omittedNodes++
		}
	}
	o.recordStep(origin, name, kind, limit, stats)
	for i := range o.usage {
		u := &o.usage[i]
		if u.Origin == origin && u.WorkerLimit == limit {
			u.Commands++
			u.CPUSeconds += cpu.Seconds()
			u.Excess = u.Excess || excess
			return
		}
	}
	if len(o.usage) >= 8 {
		o.omitted++
		return
	}
	o.usage = append(o.usage, CommandUsage{Origin: origin, WorkerLimit: limit, Commands: 1, CPUSeconds: cpu.Seconds(), Excess: excess})
}

func (l *Lease) result() HistoryEntry {
	o := &l.observation
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.claim
	r := HistoryEntry{signals: o.signals, droppedSignals: o.droppedSignals, runners: o.runners, Nodes: o.nodes, OmittedNodes: o.omittedNodes, Compilers: o.compilers, OmittedCompilers: o.omittedCompilers, points: o.points, steps: o.steps, omittedSteps: o.omittedSteps, IntervalSamples: o.samples, UnknownExcess: o.unknown, ExcessDetails: append([]ExcessDetail(nil), o.details...), ShortExcess: o.short, LongExcess: o.long, Usage: append([]CommandUsage(nil), o.usage...), Omitted: o.omitted, ID: e.ID, Class: e.Class, Priority: e.Priority, Pool: e.Pool, Origin: e.Origin, ReservedCores: e.Cores, WorkerLimit: e.WorkerLimit, QueuedAt: e.QueuedAt, StartedAt: e.StartedAt, EndedAt: time.Now().UTC(), WaitedCommands: o.waited, WorkerSignal: "unknown"}
	if elapsed := time.Since(o.start); o.waited > 0 && elapsed > 0 {
		seconds := o.cpu.Seconds()
		avg := seconds / elapsed.Seconds()
		r.CPUSeconds = &seconds
		r.AverageCores = &avg
		if o.over || e.WorkerLimit > 0 {
			r.WorkerSignal = "no_observed_excess"
			if o.over || avg > float64(e.WorkerLimit) {
				r.WorkerSignal = "observed_excess"
			}
		}
	}
	return r
}

func observationWarning(name string) {
	_, _ = fmt.Fprintf(os.Stderr, "dva: could not record resource %s\n", name)
}

func readPrivateData(path string, dst any) error {
	f, err := openPrivateRegular(path, os.O_RDONLY)
	if err != nil {
		return err
	}
	const maxSize = 8 << 20
	b, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if len(b) > maxSize {
		return errors.New("resource observation exceeds size limit")
	}
	return json.Unmarshal(b, dst)
}

func recent(dir string) ([]HistoryEntry, error) {
	rows := []HistoryEntry{}
	err := readPrivateData(filepath.Join(dir, "history"), &rows)
	if errors.Is(err, os.ErrNotExist) {
		return []HistoryEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	return rows[:min(len(rows), historyLimit)], nil
}

// Writers already hold state.lock. An observation failure must not leave
// a completed claim active or invalidate the child's exit status.
func (l *Lease) archive() {
	result := l.result()
	if err := recordUsage(l.dir, result); err != nil {
		observationWarning("hourly usage")
	}
	rows, err := recent(l.dir)
	if err == nil {
		rows = append([]HistoryEntry{result}, rows[:min(len(rows), historyLimit-1)]...)
		err = writeData(l.dir, "history", rows)
	}
	if err != nil {
		observationWarning("history")
	}
}

// History reads an atomic snapshot. It never creates host state.
func History(ctx context.Context, dir string) ([]HistoryEntry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return []HistoryEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm() != 0700 || !owned(info) {
		return nil, errors.New("invalid resource state directory")
	}
	return recent(dir)
}
