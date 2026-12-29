//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func clearFixture(t *testing.T) (RequestStore, []QueueRequestRecord) {
	t.Helper()
	s := newTestStore(t)
	lock, err := s.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseStoreLock(lock)
	states := []string{RequestPending, RequestPass, RequestUnknown, RequestRunning, RequestPending, "future", RequestFail, RequestPending}
	out := make([]QueueRequestRecord, 0, len(states))
	for i, state := range states {
		r := testRecord(fmt.Sprintf("key-%d", i))
		r.Version, r.ID, r.State = 1, fmt.Sprintf("20261201T000000Z-%08x", i+1), state
		r.RequestedAt = time.Date(2026, 12, 1, 0, 0, 0, i, time.UTC)
		switch i {
		case 4:
			r.LeaseClaim = "held"
		case 6:
			r.UID++
		case 7:
			r.CommonDir = "/other/.git"
		}
		if err := s.writeRecord(r); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return s, out
}

func TestClearQueueScopesAndPreservesActiveRequests(t *testing.T) {
	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		scope    string
		selected []int
		deleted  bool
	}{
		{"pending", []int{0}, false},
		{"finished", []int{1, 2}, true},
		{"all", []int{0, 1, 2}, true},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			s, recs := clearFixture(t)
			repo := recs[0].LocalCloneID()
			plan, err := s.ClearQueue(now, tc.scope, repo, "")
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			for _, idx := range tc.selected {
				want = append(want, recs[idx].ID)
			}
			if !reflect.DeepEqual(plan.Candidates, want) || len(plan.Digest) != 64 ||
				plan.Excluded["active"] != 2 || plan.Excluded["other_owner"] != 1 ||
				plan.Excluded["other_repository"] != 1 || plan.Excluded["unknown_state"] != 1 {
				t.Fatalf("unexpected plan: %+v", plan)
			}
			if tc.deleted {
				for _, idx := range tc.selected {
					if err := os.WriteFile(filepath.Join(s.Dir, recs[idx].ID+".junit.zip"), []byte("fixture"), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			result, err := s.ClearQueue(now, tc.scope, repo, plan.Digest)
			if err != nil || !reflect.DeepEqual(result.Changed, want) {
				t.Fatalf("result %+v %v", result, err)
			}
			for _, idx := range tc.selected {
				got, err := s.Get(recs[idx].ID)
				if tc.deleted {
					if !errors.Is(err, ErrUnknownRequest) {
						t.Fatalf("request remains: %+v %v", got, err)
					}
					if _, err := os.Stat(filepath.Join(s.Dir, recs[idx].ID+".junit.zip")); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("JUnit remains: %v", err)
					}
				} else if err != nil || got.State != RequestCancelled || got.CancelDetail != "queue clear plan "+plan.Digest || !got.FinishedAt.Equal(now) {
					t.Fatalf("unexpected cancellation: %+v %v", got, err)
				}
			}
			for _, idx := range []int{3, 4, 5, 6, 7} {
				got, err := s.Get(recs[idx].ID)
				if err != nil || !reflect.DeepEqual(got, recs[idx]) {
					t.Fatalf("protected %d changed: %+v %v", idx, got, err)
				}
			}
		})
	}
}

func TestClearQueueRejectsStalePlanAndInvalidInputs(t *testing.T) {
	s, recs := clearFixture(t)
	now := time.Now()
	plan, err := s.ClearQueue(now, "all", "all", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cancel(recs[0].ID, "operator"); err != nil {
		t.Fatal(err)
	}
	result, err := s.ClearQueue(now, "all", "all", plan.Digest)
	if !errors.Is(err, ErrClearPlanChanged) || len(result.Changed) != 0 {
		t.Fatalf("stale apply %+v %v", result, err)
	}
	for _, input := range []struct{ scope, repo, digest string }{
		{"wrong", "all", ""}, {"all", "", ""}, {"all", strings.Repeat("A", 64), ""},
		{"all", "all", "bad"},
	} {
		if _, err := s.ClearQueue(now, input.scope, input.repo, input.digest); err == nil {
			t.Fatalf("accepted %+v", input)
		}
	}
}

func TestClearQueueRefusesActiveDrainAndRetainedClaim(t *testing.T) {
	s, recs := clearFixture(t)
	now := time.Now()
	paths := drainPaths{Drain: filepath.Join(filepath.Dir(s.Dir), "drain")}
	if err := makeDrainDirs(paths); err != nil {
		t.Fatal(err)
	}
	lock, err := openOrCreatePrivate(filepath.Join(paths.Drain, "drain.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if err := tryLock(lock); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClearQueue(now, "all", "all", ""); err == nil {
		t.Fatal("clear planned while drain held its lock")
	}
	if err := unlock(lock); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	dirs := paths.dirs()
	hash := drainTreeHash(recs[0].CommonDir)
	if err := dirs.writePair(hash, pairFile{RequestID: recs[0].ID, ClaimID: strings.Repeat("a", 32), CommonDir: recs[0].CommonDir}); err != nil {
		t.Fatal(err)
	}
	plan, err := s.ClearQueue(now, "all", "all", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range plan.Candidates {
		if id == recs[0].ID {
			t.Fatal("retained claim was selected")
		}
	}
	if plan.Excluded["active"] < 1 {
		t.Fatalf("missing retained claim: %+v", plan)
	}
}

func TestPendingClearDuringDrain(t *testing.T) {
	s, recs := clearFixture(t)
	now := time.Now()
	paths := drainPaths{Drain: filepath.Join(filepath.Dir(s.Dir), "drain")}
	if err := makeDrainDirs(paths); err != nil {
		t.Fatal(err)
	}
	lock, err := openOrCreatePrivate(filepath.Join(paths.Drain, "drain.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Close() }()
	if err := tryLock(lock); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = unlock(lock) }()
	for _, scope := range []string{"all", "finished"} {
		if _, err := s.ClearQueue(now, scope, "all", ""); err == nil {
			t.Fatalf("allowed deletion during drain: %s", scope)
		}
	}
	preview, err := s.ClearQueue(now, "pending", "all", "")
	if err != nil || !reflect.DeepEqual(preview.Candidates, []string{recs[0].ID, recs[7].ID}) {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	// A claim published between confirmation and application invalidates the plan.
	pair := pairFile{RequestID: recs[0].ID, ClaimID: strings.Repeat("a", 32), CommonDir: recs[0].CommonDir}
	if err := paths.dirs().writePair(drainTreeHash(pair.CommonDir), pair); err != nil {
		t.Fatal(err)
	}
	if result, err := s.ClearQueue(now, "pending", "all", preview.Digest); !errors.Is(err, ErrClearPlanChanged) || len(result.Changed) != 0 {
		t.Fatalf("stale preview: %+v %v", result, err)
	}
	plan, err := s.ClearQueue(now, "pending", "all", "")
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ClearQueue(now, "pending", "all", plan.Digest)
	if err != nil || !reflect.DeepEqual(result.Changed, []string{recs[7].ID}) {
		t.Fatalf("apply: %+v %v", result, err)
	}
	if _, err := s.markRunning(recs[7].ID, strings.Repeat("b", 32), drainNote{}, now); !errors.Is(err, ErrRequestCancelled) {
		t.Fatalf("late claim: %v", err)
	}
	for i, want := range map[int]string{0: RequestPending, 3: RequestRunning, 4: RequestPending, 7: RequestCancelled} {
		if rec, err := s.readRecord(recs[i].ID); err != nil || rec.State != want {
			t.Fatalf("record %d: %s, %v", i, rec.State, err)
		}
	}
}
