package resourceadmission

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestObservationBuckets(t *testing.T) {
	dir := shareDir(t)
	now := time.Now().UTC().Truncate(time.Hour).Add(time.Minute)
	l := Lease{observation: leaseObservation{claim: entry{WorkerLimit: 1, Priority: "interactive"}, start: time.Now().Add(-10 * time.Second)}}
	l.recordCommand(150*time.Millisecond, 100*time.Millisecond, Origin{}, 1, "lint", intervalStats{})
	l.recordCommand(2*time.Second, 3*time.Second, Origin{}, 1, "unsafe/path", intervalStats{longest: 2 * time.Second, samples: 5})
	l.recordCommand(time.Second, time.Second, Origin{}, 1, "equal", intervalStats{})
	r := l.result()
	if r.ShortExcess != 1 || r.LongExcess != 1 || len(r.ExcessDetails) != 2 || r.ExcessDetails[0].Step != "lint" || r.ExcessDetails[1].Step != "unknown" {
		t.Fatal(r)
	}
	r.EndedAt = now
	if err := recordUsage(dir, r); err != nil {
		t.Fatal(err)
	}
	r.Pool = QueuePool
	if err := recordUsage(dir, r); err != nil {
		t.Fatal(err)
	}
	if err := recordUsage(dir, HistoryEntry{EndedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := RecordDrain(dir, DrainEvent{At: now, Reason: "sample_load"}, &IdleSample{At: now, Idle: 33}); err != nil {
		t.Fatal(err)
	}
	rows, err := Observations(t.Context(), dir, now)
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	u := rows[0].Usage
	if u.Interactive.CPU != 3.15 || u.Queue.CPU != 3.15 || u.Queue.Short != 1 || u.Interactive.Sustained != 1 || u.Other.Completed != 1 || u.Other.Measured != 0 || rows[0].Drain.Samples[0].Idle != 33 {
		t.Fatal(rows)
	}
	later := now.Add(48 * time.Hour)
	if err := RecordDrain(dir, DrainEvent{At: later, Reason: "selected"}, nil); err != nil {
		t.Fatal(err)
	}
	rows, err = Observations(t.Context(), dir, later)
	if err != nil || len(rows) != 1 || rows[0].Usage != nil || len(rows[0].Drain.Samples) != 0 || rows[0].Drain.Reasons["selected"] != 1 {
		t.Fatal(rows, err)
	}
}

func TestObservationRejectsSymlink(t *testing.T) {
	dir := shareDir(t)
	now := time.Now()
	if err := os.Symlink("missing", filepath.Join(dir, slot(now, "drain"))); err != nil {
		t.Fatal(err)
	}
	if err := RecordDrain(dir, DrainEvent{At: now}, nil); err == nil {
		t.Fatal("accepted symlink")
	}
	if _, err := Observations(t.Context(), dir, now); err == nil {
		t.Fatal("unsafe read")
	}
}
