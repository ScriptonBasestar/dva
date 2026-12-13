//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQueueReviewLocalHistory(t *testing.T) {
	f := newIntakeFixture(t, nil)
	older := testRecord("old")
	older.ID, older.State, older.Head = "old", RequestPending, headOf(t, f.root)
	older.CommonDir = filepath.Join(f.root, ".git")
	older.RequestedAt = time.Now()
	older.Estimate.Class = "light"
	writeIntakeFile(t, filepath.Join(f.root, "src/input"), "two\n")
	commitIntakeFixture(t, f.root, "second")
	newer := older
	newer.ID, newer.Head, newer.RequestedAt = "new", headOf(t, f.root), older.RequestedAt.Add(time.Second)
	lookup := func(r QueueRequestRecord) QueueReview {
		return ReviewQueue(t.Context(), []QueueRequestRecord{older, r})[older.ID]
	}
	if got := lookup(newer); got.Relation != "ancestor" || got.NewerID != "new" || got.Class != "light" {
		t.Fatalf("unexpected review: %+v", got)
	}
	missing := newer
	missing.Head = strings.Repeat("a", 40)
	if got := lookup(missing); got.Relation != "unknown" {
		t.Fatalf("missing object: %+v", got)
	}
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.Base = older.Head },
		func(r *QueueRequestRecord) { r.Top += "2" },
		func(r *QueueRequestRecord) { r.Profile = "other" },
		func(r *QueueRequestRecord) { r.Fresh = true },
		func(r *QueueRequestRecord) { r.State = RequestRunning },
		func(r *QueueRequestRecord) { r.Attempts = 1 },
		func(r *QueueRequestRecord) { r.EnvFiles = []RequestEnvFile{{Path: "other"}} },
		func(r *QueueRequestRecord) { r.Head = older.Head },
	} {
		r := newer
		change(&r)
		if got := lookup(r); got.NewerID != "" {
			t.Fatalf("unrelated request compared: %+v", got)
		}
	}
}
