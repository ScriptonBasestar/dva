//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func replayFixture(t *testing.T) (targetFixture, QueueRequestRecord, QueueRequestRecord) {
	t.Helper()
	f := newTargetFixture(t)
	other := f.worktree(t, "rebased", headOf(t, f.dev))
	a := f.commit(t, f.dev, "exact")
	writeTreeFile(t, filepath.Join(other, "advance"), "independent")
	commitIntakeFixture(t, other, "advance")
	b := f.commit(t, other, "exact")
	legacy := func(h string) QueueRequestRecord {
		r := f.recorded(t, IntakeRequest{Dir: f.dev, Head: h, Policy: "all", QueueIntent: QueueIntent{QueuePurpose: "required"}})
		r.QueuePolicy = ""
		if err := f.store.writeRecord(r); err != nil {
			t.Fatal(err)
		}
		return f.record(t, r.ID)
	}
	return f, legacy(a), legacy(b)
}

func replayReceipt(t *testing.T, f targetFixture, r *QueueRequestRecord, status, digest, letter string) {
	t.Helper()
	dir := filepath.Join(filepath.Dir(f.store.Dir), "ci")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat(letter, 32)
	r.Receipt = filepath.Join(dir, id+".json")
	report := Report{ID: id, Profile: r.Profile, Status: status, Steps: []StepReport{{Status: status}}, Provenance: &ReceiptProvenance{Version: 1, ProfileSHA256: digest}, Request: &RequestObservation{ID: r.ID, Root: r.Root, Head: r.Head, Base: r.Base, Attempt: r.Attempts}}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.Receipt, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.store.writeRecord(*r); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyReplayRetries(t *testing.T) {
	t.Parallel()
	f, a, b := replayFixture(t)
	proof, ok := replayProfile(t.Context(), a)
	if !ok {
		t.Fatal("missing profile")
	}
	for i, r := range []*QueueRequestRecord{&a, &b} {
		r.FirstClaimedAt = time.Now().UTC()
		r.RetryQueuedAt = r.FirstClaimedAt.Add(time.Nanosecond)
		r.Attempts, r.Reason = 1, "timed_out"
		r.DrainAttempts = []DrainAttempt{{At: r.FirstClaimedAt, Reason: "running", Worker: &QueueWorker{Attempt: 1}}, {At: r.RetryQueuedAt, Reason: r.Reason}, {PreclaimHold: holdCPULoad}}
		replayReceipt(t, f, r, r.Reason, proof.Profile, []string{"a", "b"}[i])
	}
	if !b.canJoinFlight(drainNote{}) {
		t.Fatal("legacy snapshot must be eligible before replay")
	}
	bad := a
	bad.Receipt = b.Receipt
	if f.store.replayPending(bad, proof) {
		t.Fatal("foreign timeout")
	}
	if _, err := f.store.Supersede(t.Context(), b.ID, false); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, a.ID, b.ID)
	if old := f.record(t, a.ID); old.Receipt != a.Receipt || old.Attempts != 1 || !old.RetryQueuedAt.Equal(a.RetryQueuedAt) {
		t.Fatal("retry history lost")
	}
	// A drain using the earlier snapshot must not settle the new obligation.
	updated, err := f.store.recordResult(b.ID, drainResult{State: RequestPass, Reason: ReasonJoined, Receipt: "unbound"}, 2, time.Now().UTC())
	if err != nil || updated.State != RequestPending || updated.Receipt != b.Receipt || updated.Reason != b.Reason {
		t.Fatalf("late join consumed replay: %+v %v", updated, err)
	}
	b = f.record(t, b.ID)
	if b.canJoinFlight(drainNote{}) || b.Attempts != 1 || !b.WaitStart().Equal(a.RequestedAt) {
		t.Fatal("keeper lost binding, retry or age")
	}
	check := func(state string) {
		got := f.store.ResolveSuccessor(t.Context(), a.ID)
		if got == nil || got.EffectiveResult != state || got.Satisfied != (state == RequestPass) {
			t.Fatalf("want %s, got %+v", state, got)
		}
	}
	check(RequestPending)
	b.State, b.Attempts = RequestPass, 2
	replayReceipt(t, f, &b, "succeeded", "wrong", "c")
	check("unresolved")
	replayReceipt(t, f, &b, "succeeded", proof.Profile, "c")
	check(RequestPass)
	if _, err := f.store.Result(a.ID); err == nil {
		t.Fatal("invented direct evidence")
	}
}

func TestLegacyReplayScope(t *testing.T) {
	t.Parallel()
	f, a, b := replayFixture(t)
	proof, ok := replayProfile(t.Context(), a)
	if !ok {
		t.Fatal("missing profile")
	}
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.QueuePolicy = "all" },
		func(r *QueueRequestRecord) { r.QueuePurpose = "user" },
		func(r *QueueRequestRecord) { r.Fresh = true },
		func(r *QueueRequestRecord) { r.Base = a.Head },
		func(r *QueueRequestRecord) { r.Profile = "plain" },
		func(r *QueueRequestRecord) { r.EnvFiles = nil },
		func(r *QueueRequestRecord) { r.UID++ },
		func(r *QueueRequestRecord) { r.LeaseClaim = "claim" },
		func(r *QueueRequestRecord) { r.State = RequestRunning },
		func(r *QueueRequestRecord) { r.LiveJoins = nil },
		func(r *QueueRequestRecord) { r.Attempts = 1 },
	} {
		copy := a
		change(&copy)
		if replayScope(copy, b) && f.store.replayPending(copy, proof) {
			t.Fatalf("unsafe replay %+v", copy)
		}
	}
	joined := b
	n := uint64(1)
	joined.LiveJoins = &n
	if err := f.store.writeRecord(joined); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.publishReplays(b, []replayLink{{a, b}}, proof); err == nil || f.record(t, a.ID).State != RequestPending {
		t.Fatal("lost concurrent join")
	}
}

func TestLegacyReplayViaIntegratedRecord(t *testing.T) {
	t.Parallel()
	f, a, b := replayFixture(t)
	// The keeper descends from the replayed commit, not the original one.
	dir := f.worktree(t, "integrated", b.Head)
	ancestor := f.recorded(t, IntakeRequest{Dir: dir, Head: f.commit(t, dir, "ancestor"), Policy: "all", QueueIntent: QueueIntent{QueuePurpose: "required"}})
	c := f.recorded(t, IntakeRequest{Dir: dir, Head: f.commit(t, dir, "integrated"), Policy: "all", QueueIntent: QueueIntent{QueuePurpose: "required"}})
	f.integrate(t, c.Head)
	b.State, b.Reason, b.SupersededBy = RequestCancelled, "superseded", c.ID
	for _, r := range []*QueueRequestRecord{&a, &b, &ancestor, &c} {
		r.QueuePurpose, r.QueuePolicy, r.SupersedeBranch, r.ReplacementOff = "optional", "latest-pending", developTracking, ""
		if r == &a {
			r.SupersedeBranch = "refs/heads/topic"
		}
		if err := f.store.writeRecord(*r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.store.Supersede(t.Context(), c.ID, false); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, a.ID, b.ID)
	f.wantReplaced(t, ancestor.ID, c.ID)
	got := f.store.ResolveSuccessor(t.Context(), a.ID)
	if got == nil || got.EffectiveResult != RequestPending || got.ResolvedRequestID != c.ID || len(got.Chain) != 3 {
		t.Fatalf("chain %+v", got)
	}
}
