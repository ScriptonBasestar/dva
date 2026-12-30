//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestPruneProtectsRequestsAndRecordsCancellation(t *testing.T) {
	s := newTestStore(t)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	zero, one := uint64(0), uint64(1)
	cases := []struct {
		name string
		edit func(*QueueRequestRecord)
	}{
		{"eligible", func(*QueueRequestRecord) {}},
		{"required", func(r *QueueRequestRecord) { r.QueuePurpose = "required" }},
		{"user", func(r *QueueRequestRecord) { r.QueuePurpose = "user" }},
		{"unknown", func(r *QueueRequestRecord) { r.QueuePurpose = "" }},
		{"foreign", func(r *QueueRequestRecord) { r.UID++ }},
		{"joined", func(r *QueueRequestRecord) { r.LiveJoins = &one }},
		{"legacy", func(r *QueueRequestRecord) { r.LiveJoins = nil }},
		{"attempt", func(r *QueueRequestRecord) { r.Attempts++ }},
		{"fresh", func(r *QueueRequestRecord) { r.Fresh = true }},
		{"running", func(r *QueueRequestRecord) { r.State, r.LeaseClaim = RequestRunning, "lease" }},
		{"young", func(r *QueueRequestRecord) { r.RequestedAt = now.Add(-23 * time.Hour) }},
		{"focus", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: focusHoldReason}}
		}},
		{"legacy boundary", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: legacyBoundaryExample}, {Reason: focusHoldReason}}
		}},
		{"admission boundary", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: ReasonWindowBoundary, PreclaimHold: holdFocusBoundary}}
		}},
		{"watchdog", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: ReasonWindowBoundary, Mode: modeFocus}}
		}},
		{"resource holds", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad}, {PreclaimHold: holdSwap}, {PreclaimHold: holdPressure}}
		}},
	}
	lock, err := s.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range cases {
		r := testRecord(c.name)
		r.Version = 1 // requests without a comparison base use the original store format
		r.ID = fmt.Sprintf("20261201T000000Z-%08x", i+1)
		r.State, r.RequestedAt = RequestPending, now.Add(-48*time.Hour)
		r.QueuePurpose, r.LiveJoins = "optional", &zero
		c.edit(&r)
		if err := s.writeRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	releaseStoreLock(lock)
	plan, err := s.Prune(now, 24*time.Hour, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"20261201T000000Z-00000001", "20261201T000000Z-0000000c", "20261201T000000Z-0000000d", "20261201T000000Z-0000000e", "20261201T000000Z-00000010"}
	if plan.RetentionDetails["other_drain_history"] != 1 || plan.RetentionDetails["joined_request"] != 1 ||
		plan.RetentionDetails["join_history_unknown"] != 1 || plan.Excluded["joined_or_attempted"] != 6 {
		t.Fatalf("lost retention details: %+v", plan)
	}
	if !reflect.DeepEqual(plan.Candidates, want) || len(plan.Digest) != 64 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	after, err := s.Get(want[0])
	if err != nil || after.State != RequestPending {
		t.Fatalf("planning changed store: %+v %v", after, err)
	}
	applied, err := s.Prune(now, 24*time.Hour, plan.Digest)
	if err != nil || !reflect.DeepEqual(applied.Cancelled, want) {
		t.Fatalf("apply: %+v %v", applied, err)
	}
	after, err = s.Get(want[0])
	if err != nil || after.State != RequestCancelled || after.Reason != "cancelled_by_owner" ||
		after.CancelDetail != "queue prune plan "+plan.Digest || !after.FinishedAt.Equal(now) {
		t.Fatalf("cancel audit: %+v %v", after, err)
	}
	other, err := s.Get("20261201T000000Z-00000002")
	if err != nil || other.State != RequestPending || other.UID != os.Getuid() {
		t.Fatalf("required request changed: %+v %v", other, err)
	}
}

func TestResourceHoldRetainsUncertainHistory(t *testing.T) {
	zero := uint64(0)
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.QueuePolicy = "all" },
		func(r *QueueRequestRecord) { r.Executor = "remote" },
		func(r *QueueRequestRecord) { r.FederationScope = "remote" },
		func(r *QueueRequestRecord) { r.DrainAttempts[0].Worker = &QueueWorker{} },
		func(r *QueueRequestRecord) { r.DrainAttempts[0].Mode = modeLoad },
		func(r *QueueRequestRecord) { r.DrainAttempts = append(r.DrainAttempts, DrainAttempt{Reason: "load"}) },
	} {
		r := testRecord("held")
		r.State, r.QueuePurpose, r.LiveJoins, r.RequestedAt = RequestPending, "optional", &zero, time.Now()
		r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad}}
		change(&r)
		if got := r.pruneBlocker(); got != "other_drain_history" {
			t.Errorf("unexpected blocker %q for %+v", got, r)
		}
	}
}

func TestPruneRefusesChangedPlanBeforeWrites(t *testing.T) {
	s := newTestStore(t)
	r := testRecord("one")
	r.QueuePurpose = "optional"
	res, err := s.submit(r, false)
	if err != nil {
		t.Fatal(err)
	}
	now := res.Record.RequestedAt.Add(48 * time.Hour)
	plan, err := s.Prune(now, 24*time.Hour, "")
	if err != nil || len(plan.Candidates) != 1 {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	if err := s.noteAttempt(res.Record.ID, focusHoldReason, drainNote{}, now); err != nil {
		t.Fatal(err)
	}
	applied, err := s.Prune(now, 24*time.Hour, plan.Digest)
	if !errors.Is(err, ErrPrunePlanChanged) || len(applied.Cancelled) != 0 {
		t.Fatalf("changed plan accepted: %+v %v", applied, err)
	}
	got, err := s.Get(res.Record.ID)
	if err != nil || got.State != RequestPending {
		t.Fatalf("changed plan mutated request: %+v %v", got, err)
	}
	if _, err := s.Prune(now, time.Hour, ""); err == nil {
		t.Fatal("accepted age under 24 hours")
	}
}
