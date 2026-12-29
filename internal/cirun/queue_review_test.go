//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestQueueReviewSnapshotFields(t *testing.T) {
	dir := t.TempDir()
	end := time.Now().UTC()
	rows := []QueueRequestRecord{
		{ID: "waiting", State: RequestPending, CommonDir: dir, Attempts: 1},
		{ID: "missing", State: RequestPending},
		{ID: "active", State: RequestRunning, FinishedAt: end},
		{ID: "done", State: RequestCancelled, FinishedAt: end, CommonDir: dir},
		{ID: "legacy", State: RequestPass},
	}
	got := ReviewQueue(t.Context(), rows)
	if got["waiting"].RepositoryLocalID != localCloneID(dir) || got["missing"].RepositoryLocalID != "" {
		t.Fatalf("invalid clone projection: %+v", got)
	}
	if len(got) != 3 || got["done"] != (QueueReview{FinishedAt: end}) {
		t.Fatalf("invalid terminal projection: %+v", got)
	}
}

func TestQueueSupersedePending(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"opt-in", "default", "pinned", "joined", "other-branch", "rerun", "claimed", "new-pinned"} {
		t.Run(mode, func(t *testing.T) {
			spec := intakeConfig
			if mode != "default" {
				spec = strings.Replace(spec, "    full:\n", "    full:\n      queue_supersede_pending: true\n", 1)
			}
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			first := IntakeRequest{CheckDirty: true, Rerun: mode == "rerun"}
			if mode == "pinned" {
				first.Head = headOf(t, f.root)
			}
			old := f.submit(t, first)
			if old.Intake != IntakeRecorded {
				t.Fatalf("initial intake: %+v", old)
			}
			switch mode {
			case "joined":
				if joined := f.submit(t, IntakeRequest{Head: old.Record.Head}); joined.Intake != IntakeLive {
					t.Fatalf("join: %+v", joined)
				}
			case "claimed":
				if _, err := f.store.markRunning(old.Record.ID, "lease", drainNote{}, time.Now()); err != nil {
					t.Fatal(err)
				}
			case "other-branch":
				if err := runGit(f.root, "checkout", "-q", "-b", "another-branch"); err != nil {
					t.Fatal(err)
				}
			}
			writeTreeFile(t, filepath.Join(f.root, "src/input"), "two\n")
			commitIntakeFixture(t, f.root, "newer")
			second := IntakeRequest{CheckDirty: true}
			if mode == "new-pinned" {
				second.Head = headOf(t, f.root)
			}
			next := f.submit(t, second)
			if next.Intake != IntakeRecorded || next.Detail != "" {
				t.Fatalf("second intake: %+v", next)
			}
			got, err := f.store.Get(old.Record.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "opt-in" {
				if got.State != RequestCancelled || got.Reason != "superseded" || !strings.Contains(got.CancelDetail, next.Record.ID) || got.FinishedAt.IsZero() {
					t.Fatalf("not superseded: %+v", got)
				}
			} else if got.State == RequestCancelled {
				t.Fatalf("protected request cancelled: %+v", got)
			}
		})
	}
}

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
	t.Run("required hold before claim", func(t *testing.T) {
		old, next := older, newer
		old.QueuePurpose, next.QueuePurpose = "required", "required"
		old.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad}}
		next.DrainAttempts = []DrainAttempt{{PreclaimHold: "debounce"}}
		review := func() QueueReview { return ReviewQueue(t.Context(), []QueueRequestRecord{old, next})[old.ID] }
		if got := review(); got.NewerID != next.ID || got.Relation != "ancestor" || got.ReplacementRetentionReason != "protected_purpose" {
			t.Fatalf("missing protected comparison: %+v", got)
		}
		old.DrainAttempts = append(old.DrainAttempts, DrainAttempt{Reason: "unknown"})
		if got := review(); got.NewerID != "" {
			t.Fatalf("ambiguous history: %+v", got)
		}
	})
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
