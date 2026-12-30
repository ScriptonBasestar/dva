//go:build darwin || linux

package cirun

import "testing"

func TestRefreshQueueTarget(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	f.git(t, f.root, "remote", "add", "origin", f.root)
	a := f.commit(t, f.dev, "before")
	f.integrate(t, a)
	in := IntakeRequest{Dir: f.dev, Head: a, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	first := f.recorded(t, in)
	in.Head = f.commit(t, f.dev, "after")
	second := f.seedPending(t, in)
	ctx := t.Context()
	before, err := f.store.PreviewConsolidation(ctx)
	if err != nil || before.Saved != 0 || before.Retained[second.ID] != "no_newer_scope" {
		t.Fatalf("preview: %+v %v", before, err)
	}
	if _, err := f.store.RefreshQueueTarget(ctx, t.TempDir(), second.ID); err == nil {
		t.Fatal("accepted unrelated checkout")
	}
	ref, err := f.store.RefreshQueueTarget(ctx, f.dev, second.ID)
	if err != nil || ref != developTracking {
		t.Fatalf("refresh: %q %v", ref, err)
	}
	after, err := f.store.PreviewConsolidation(ctx)
	if err != nil || after.Replacements[first.ID] != second.ID || f.record(t, first.ID).State != RequestPending {
		t.Fatalf("refresh changed queue or lost proof: %+v %v", after, err)
	}
	if _, err := f.store.Supersede(ctx, second.ID, false); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, first.ID, second.ID)
	// The tracking ref has advanced beyond the remote. Never rewind it.
	ahead := f.worktree(t, "ahead", in.Head)
	h := f.commit(t, ahead, "local tracking advance")
	f.integrate(t, h)
	if _, err := f.store.RefreshQueueTarget(ctx, f.root, second.ID); err == nil {
		t.Fatal("accepted rewind")
	}
	got, err := requestGitOutput(ctx, f.root, "rev-parse", developTracking)
	if err != nil || got != h+"\n" {
		t.Fatalf("lost tracking ref: %q %v", got, err)
	}
}
