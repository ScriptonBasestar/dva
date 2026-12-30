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
	Repository string `json:"repository,omitempty"`
	Profile    string `json:"profile,omitempty"`
	Actor      string `json:"actor,omitempty"`
	Route      string `json:"route,omitempty"`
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
	return Origin{Repository: label(o.Repository), Profile: label(o.Profile), Actor: label(o.Actor), Route: label(o.Route)}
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
	ExcessDetails []ExcessDetail `json:"excess_details,omitempty"`
	ShortExcess   int            `json:"short_excess,omitempty"`
	LongExcess    int            `json:"long_excess,omitempty"`
	Usage         []CommandUsage `json:"command_usage,omitempty"`
	Omitted       int            `json:"ungrouped_commands,omitempty"`
	ID            string         `json:"id"`
	Class         string         `json:"class"`
	Priority      string         `json:"priority"`
	Pool          string         `json:"pool,omitempty"`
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
	details     []ExcessDetail
	short, long int
	mu          sync.Mutex
	claim       entry
	start       time.Time
	cpu         time.Duration
	waited      int
	over        bool
	usage       []CommandUsage
	omitted     int
}

// ObserveWait includes descendants accounted for by the OS at wait(2).
// It cannot count detached work or prove a hard limit on concurrent threads.
func (l *Lease) ObserveWait(state *os.ProcessState, elapsed time.Duration) {
	l.ObserveCommand(state, elapsed, Origin{}, 0, "resource-run")
}

func (l *Lease) ObserveCommand(state *os.ProcessState, elapsed time.Duration, origin Origin, limit int, step string) {
	if state == nil || l == nil {
		return
	}
	l.observeCPU(state.UserTime()+state.SystemTime(), elapsed, origin, limit, step)
}

func (l *Lease) observeCPU(cpu, elapsed time.Duration, origin Origin, limit int, steps ...string) {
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
	excess := limit > 0 && elapsed > 0 && cpu.Seconds()/elapsed.Seconds() > float64(limit)
	o.over = o.over || excess
	if excess {
		kind := "short"
		if elapsed >= time.Second {
			kind = "long"
			o.long++
		} else {
			o.short++
		}
		if len(o.details) < 16 {
			name := ""
			if len(steps) > 0 {
				name = (Origin{Profile: steps[0]}).safe().Profile
			}
			if name == "" {
				name = "unknown"
			}
			o.details = append(o.details, ExcessDetail{Origin: origin, Step: name, Limit: limit, CPU: cpu.Seconds(), Elapsed: elapsed.Seconds(), Kind: kind})
		}
	}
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
	r := HistoryEntry{ExcessDetails: append([]ExcessDetail(nil), o.details...), ShortExcess: o.short, LongExcess: o.long, Usage: append([]CommandUsage(nil), o.usage...), Omitted: o.omitted, ID: e.ID, Class: e.Class, Priority: e.Priority, Pool: e.Pool, Origin: e.Origin, ReservedCores: e.Cores, WorkerLimit: e.WorkerLimit, QueuedAt: e.QueuedAt, StartedAt: e.StartedAt, EndedAt: time.Now().UTC(), WaitedCommands: o.waited, WorkerSignal: "unknown"}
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
	const maxSize = 4 << 20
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
