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
	l.observeCPU(2*time.Second, time.Second)
	l.observeCPU(time.Second, 2*time.Second)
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
