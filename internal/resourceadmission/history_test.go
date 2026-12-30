package resourceadmission

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLeaseHistory(t *testing.T) {
	withCPUs(t, 20)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir, p := shareDir(t), sharePolicy()
	origin := Origin{Repository: "project", Profile: "dev", Actor: "codex", Route: "queue"}
	l, err := AcquireShare(ctx, dir, p, "p", "light", "background", Share{Pool: QueuePool, Cores: 2, Origin: origin, WorkerCap: 1})
	if err != nil {
		t.Fatal(err)
	}
	active, err := Status(ctx, dir, "p")
	if err != nil || len(active) != 1 || active[0].Origin != origin || active[0].ReservedCores != 2 {
		t.Fatalf("%+v %v", active, err)
	}
	l.recordCommand(2*time.Second, time.Second, Origin{}, 0, "test", intervalStats{})
	l.recordCommand(time.Second, 2*time.Second, Origin{}, 0, "test", intervalStats{})
	if err = l.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := History(ctx, dir)
	if err != nil || len(rows) != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
	r := rows[0]
	if r.ID != l.ID() || r.Origin != origin || r.ReservedCores != 2 || r.WorkerLimit != 1 || r.WaitedCommands != 2 || r.CPUSeconds == nil || *r.CPUSeconds != 3 || r.WorkerSignal != "observed_excess" {
		t.Fatalf("%+v", r)
	}
	if err = writeData(dir, "history", make([]HistoryEntry, historyLimit)); err != nil {
		t.Fatal(err)
	}
	l, err = Acquire(ctx, dir, p, "p", "light", "normal")
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err = History(ctx, dir)
	if err != nil || len(rows) != historyLimit || rows[0].ID != l.ID() || rows[0].CPUSeconds != nil || rows[0].WorkerSignal != "unknown" {
		t.Fatalf("history count %d err %v", len(rows), err)
	}
}

func TestUnsafeHistoryCannotBlockCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir := shareDir(t)
	if err := os.Symlink("state.lock", filepath.Join(dir, "history")); err != nil {
		t.Fatal(err)
	}
	l, err := Acquire(ctx, dir, sharePolicy(), "p", "light", "normal")
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = History(ctx, dir); err == nil {
		t.Fatal("followed symlink")
	}
	if rows, err := Status(ctx, dir, "p"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if (Origin{Profile: "/private/path"}).safe().Profile != "" {
		t.Fatal("unsafe label")
	}
}

func TestBorrowedAndParallelCommandLimits(t *testing.T) {
	heavy := Origin{Repository: "one", Profile: "full", Route: "queue"}
	light := Origin{Repository: "two", Profile: "dev", Route: "queue"}
	l := &Lease{observation: leaseObservation{start: time.Now().Add(-10 * time.Second), claim: entry{Origin: heavy, WorkerLimit: 4}}}
	l.recordCommand(2*time.Second, time.Second, light, 1, "test", intervalStats{})
	l.recordCommand(3*time.Second, time.Second, heavy, 2, "test", intervalStats{})
	l.recordCommand(time.Second, time.Second, heavy, 2, "test", intervalStats{})
	r := l.result()
	if len(r.Usage) != 2 || r.Usage[0].Origin != light || r.Usage[0].WorkerLimit != 1 || !r.Usage[0].Excess || r.Usage[1].Origin != heavy || r.Usage[1].Commands != 2 || !r.Usage[1].Excess || *r.CPUSeconds != 6 || r.WorkerSignal != "observed_excess" {
		t.Fatalf("%+v", r)
	}
}
