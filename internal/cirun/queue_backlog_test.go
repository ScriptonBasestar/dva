//go:build darwin || linux

package cirun

import (
	"fmt"
	"strings"
	"testing"
)

func TestBacklogReconcilesOnlyVerifiedOptional(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	// A legacy request from before the default, with no project policy.
	writeTreeFile(t, f.dev+"/dva.yml", strings.Replace(intakeConfig, "ci:\n", "ci:\n  queue_target: develop\n", 1))
	commitIntakeFixture(t, f.dev, "use defaults")
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	in := IntakeRequest{Dir: f.dev, Head: a, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	first := f.recorded(t, in)
	if first.QueuePolicy != "latest-pending" || first.SupersedeBranch != developTracking {
		t.Fatalf("default %+v", first)
	}
	first.QueuePolicy, first.SupersedeBranch, first.ReplacementOff = "", "", replacementOffPolicy
	first.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad}}
	if err := f.store.writeRecord(first); err != nil {
		t.Fatal(err)
	}
	b := f.commit(t, f.dev, "b")
	in.Head = b
	second := f.seedPending(t, in)
	plan, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Saved != 0 {
		t.Fatalf("unintegrated: %+v %v", plan, err)
	}
	f.integrate(t, b)
	plan, err = f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Replacements[first.ID] != second.ID || f.record(t, first.ID).State != RequestPending {
		t.Fatalf("%+v %v", plan, err)
	}
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.QueuePurpose = "user" },
		func(r *QueueRequestRecord) { r.QueuePurpose = "required" },
		func(r *QueueRequestRecord) { r.QueuePolicy = "all" },
		func(r *QueueRequestRecord) { r.LiveJoins = nil },
		func(r *QueueRequestRecord) { r.Attempts = 1 },
		func(r *QueueRequestRecord) { r.ReplacementOff = replacementOffWaitHandoff },
		func(r *QueueRequestRecord) { r.ReplacementOff = replacementOffRerunFresh },
		func(r *QueueRequestRecord) { r.QueueSeries = "pinned" },
	} {
		copy := first
		change(&copy)
		if _, ok := backlogCandidate(t.Context(), copy, map[string]string{}); ok {
			t.Fatalf("eligible %+v", copy)
		}
	}
	if _, err := f.store.Supersede(t.Context(), second.ID, false); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, first.ID, second.ID)
	if got := f.record(t, second.ID); !got.FirstQueuedAt.Equal(first.RequestedAt) {
		t.Fatal("lost oldest wait")
	}
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestHostOptionalLimit(t *testing.T) {
	t.Parallel()
	rows := make([]QueueRequestRecord, heavyBacklogThreshold)
	for i := range rows {
		r := testRecord(fmt.Sprint(i))
		r.CommonDir = fmt.Sprintf("/repo%d/.git", i)
		r.Estimate.Class = "heavy"
		r.State = RequestPending
		r.QueuePurpose = "optional"
		rows[i] = r
	}
	next := rows[0]
	next.CommonDir = "/other/.git"
	refusal, _ := capacityDecision(rows, next, QueueSubmission{}, nil)
	if refusal == nil || refusal.Reason != "host_pending_limit" || refusal.Capacity.HostOptional != len(rows) {
		t.Fatalf("%+v", refusal)
	}
	for _, purpose := range []string{"required", "user"} {
		next.QueuePurpose = purpose
		if refusal, _ = capacityDecision(rows, next, QueueSubmission{}, nil); refusal != nil {
			t.Fatal(refusal)
		}
	}
	rows[0].State = RequestRunning
	next.QueuePurpose = "optional"
	if refusal, _ = capacityDecision(rows, next, QueueSubmission{}, nil); refusal != nil {
		t.Fatal(refusal)
	}
}

func TestPurposeReferenceBoundToDeclaration(t *testing.T) {
	for _, purpose := range []string{"required", "user"} {
		s := QueueSubmission{Kind: "ai_agent", QueueIntent: QueueIntent{QueuePurpose: purpose}}
		if s.checkPurposeReference("optional:ci") == nil || s.checkPurposeReference(purpose+":") == nil {
			t.Fatal("invalid reference accepted")
		}
		if err := s.checkPurposeReference(purpose + ":check-123"); err != nil || len(s.PurposeReference) != 64 || strings.Contains(s.PurposeReference, "check-123") {
			t.Fatalf("%+v %v", s, err)
		}
	}
}

func TestBacklogPreservesOriginalBranchChain(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	writeTreeFile(t, f.dev+"/dva.yml", strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_policy: latest-pending\n", 1))
	commitIntakeFixture(t, f.dev, "no target declared")
	task := f.worktree(t, "task", "develop")
	a := f.recorded(t, IntakeRequest{Dir: task, Head: f.commit(t, task, "a")})
	b := f.recorded(t, IntakeRequest{Dir: task, Head: f.commit(t, task, "b")})
	f.wantReplaced(t, a.ID, b.ID)
	if a.PendingTarget != "" || b.PendingTarget != "" {
		t.Fatal("expected legacy branch scope")
	}
	// Make the primary tracking branch available only after the legacy submissions.
	f.git(t, f.root, "remote", "add", "origin", f.root)
	f.git(t, f.root, "config", "branch.master.remote", "origin")
	f.git(t, f.root, "config", "branch.master.merge", "refs/heads/master")
	integrated := f.worktree(t, "other", b.Head)
	c := f.seedPending(t, IntakeRequest{Dir: integrated, Head: f.commit(t, integrated, "c")})
	f.git(t, f.root, "update-ref", "refs/remotes/origin/master", c.Head)
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, b.ID, c.ID)
	got := f.store.ResolveSuccessor(t.Context(), a.ID)
	if got == nil || got.EffectiveResult != RequestPending || got.ResolvedRequestID != c.ID || len(got.Chain) != 3 || got.Chain[1] != b.ID {
		t.Fatalf("lost chain: %+v", got)
	}
	prior := f.record(t, a.ID)
	moved := f.record(t, b.ID)
	prior.Top += "/other"
	if successorScope(prior, moved) {
		t.Fatal("accepted unrelated worktree")
	}
}
