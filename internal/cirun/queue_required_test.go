//go:build darwin || linux

package cirun

import (
	"path/filepath"
	"strings"
	"testing"
)

func requiredCandidate(dir, head string) IntakeRequest {
	return IntakeRequest{Dir: dir, Head: head, Policy: "latest-pending", QueueIntent: QueueIntent{QueuePurpose: "required"}}
}

func TestRequiredTransfer(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	first := f.recorded(t, requiredCandidate(f.dev, a))
	if !first.transferableRequired() || first.PendingTarget != developTracking {
		t.Fatalf("first: %+v", first)
	}
	if dupe := f.submit(t, requiredCandidate(f.dev, a)); dupe.Intake != IntakeLive || *dupe.Record.LiveJoins != 0 {
		t.Fatalf("duplicate %+v", dupe)
	}
	other := f.worktree(t, "topic", a)
	b := f.commit(t, other, "b")
	second := f.recorded(t, requiredCandidate(other, b))
	if f.record(t, first.ID).State != RequestPending {
		t.Fatal("unintegrated cross-branch transfer")
	}
	f.integrate(t, b)
	plan, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Replacements[first.ID] != second.ID {
		t.Fatalf("preview %+v %v", plan, err)
	}
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, first.ID, second.ID)
}

func TestRequiredRebaseProof(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	base := headOf(t, f.dev)
	other := f.worktree(t, "topic", base)
	a := f.commit(t, f.dev, "exact")
	writeTreeFile(t, filepath.Join(other, "unrelated"), "other")
	commitIntakeFixture(t, other, "advance")
	b := f.commit(t, other, "exact")
	prior := f.recorded(t, requiredCandidate(f.dev, a))
	next := prior
	next.Head = b
	if !replacementCovers(t.Context(), prior, next) {
		t.Fatal("identical replay onto newer base")
	}
	next.Head = f.commit(t, other, "exact ")
	if replacementCovers(t.Context(), prior, next) {
		t.Fatal("changed content covered")
	}
	next = prior
	next.RequiredProfile = strings.Repeat("0", 64)
	if prior.sameReplacementScope(next) {
		t.Fatal("profile change")
	}
	next = prior
	next.Base = base
	if prior.sameReplacementScope(next) {
		t.Fatal("base change")
	}
}

func TestRequiredPolicyAndExactJoin(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_required_policy: latest-pending\n", 1)
	f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
	in := requiredCandidate(f.root, headOf(t, f.root))
	in.Policy = ""
	first := f.submit(t, in)
	if first.Record == nil || !first.Record.transferableRequired() {
		t.Fatalf("configured: %+v", first)
	}
	in.Policy = "all"
	if res := f.submit(t, in); res.Intake != IntakeLive || res.Record.ReplacementRetentionReason() != "joined_request" {
		t.Fatalf("exact join: %+v", res)
	}
	writeTreeFile(t, filepath.Join(f.root, "change"), "second")
	commitIntakeFixture(t, f.root, "advance")
	in.Head = headOf(t, f.root)
	exact := f.submit(t, in)
	if exact.Record == nil || exact.Record.transferableRequired() || exact.Record.ReplacementRetentionReason() != "protected_purpose" {
		t.Fatalf("pinned %+v", exact)
	}
	in.Policy = "latest-only"
	wantRefusal(t, f.submit(t, in), ReasonInvalidRequest)
	in.QueuePurpose = "user"
	in.Policy = "latest-pending"
	wantRefusal(t, f.submit(t, in), ReasonInvalidRequest)
}
