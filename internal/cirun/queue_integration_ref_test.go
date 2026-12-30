//go:build darwin || linux

package cirun

import (
	"strings"
	"testing"
)

func TestIntegrationDeclaration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		data, want string
		declared   bool
	}{
		{"kind: workspace", "", false},
		{"branch: {integrationBranch: [develop]}", "develop", true},
		{"branch:\n  integrationBranch:\n    - develop\n    - main", "develop,main", true},
		{"branch: {integrationBranch: []}", "", true},
		{"branch: {integrationBranch: [develop, refs/heads/main]}", "", true},
		{"branch: {integrationBranch: [false]}", "", true},
		{"branch: {integrationBranch: release/next}", "release/next", true},
		{"branch: {integrationBranch: refs/heads/main}", "", true},
		{"branch: {integrationBranch: null}", "", true},
		{"branch: {integrationBranch: true}", "", true},
		{"branch: {integrationBranch: main, integrationBranch: next}", "", true},
		{"branch: [", "", true},
		{"kind: workspace\n---\nbranch: {integrationBranch: next}", "", true},
	} {
		names, declared := integrationDeclaration([]byte(tc.data))
		if got := strings.Join(names, ","); got != tc.want || declared != tc.declared {
			t.Errorf("%q: got (%q, %t), want (%q, %t)", tc.data, got, declared, tc.want, tc.declared)
		}
	}
}

func TestQueueIntegrationRefPinnedToCommit(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	r := f.recorded(t, IntakeRequest{Dir: f.dev, Head: headOf(t, f.dev), QueueIntent: QueueIntent{QueuePurpose: "optional"}})
	primary := map[string]string{r.CommonDir: "master"}
	for _, want := range []string{"master", "develop", "release/next", ""} {
		if want != "master" {
			writeTreeFile(t, f.dev+"/.gz-git.yaml", "branch: {integrationBranch: '"+want+"'}\n")
			commitIntakeFixture(t, f.dev, "change integration declaration")
			r.Head = headOf(t, f.dev)
		}
		if got := inferredQueueTarget(t.Context(), r, primary); got != want {
			t.Fatalf("target %q, want %q", got, want)
		}
	}
}

func TestQueueIntegrationRefLegacyBacklog(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	writeTreeFile(t, f.dev+"/dva.yml", intakeConfig)
	writeTreeFile(t, f.dev+"/.gz-git.yaml", "branch: {integrationBranch: [absent, develop, master]}\n")
	commitIntakeFixture(t, f.dev, "integration separate from primary")
	legacy := func(label string) QueueRequestRecord {
		t.Helper()
		head := f.commit(t, f.dev, label)
		record := f.recorded
		if label == "second" {
			record = f.seedPending
		}
		r := record(t, IntakeRequest{Dir: f.dev, Head: head, QueueIntent: QueueIntent{QueuePurpose: "optional"}})
		r.QueuePolicy, r.SupersedeBranch, r.PendingTarget, r.ReplacementOff = "", "", "", replacementOffPolicy
		r.RequiredProfile, r.RequiredContract = "", ""
		if err := f.store.writeRecord(r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	a := legacy("first")
	b := legacy("second")
	f.integrate(t, a.Head)
	plan, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Saved != 0 {
		t.Fatalf("unintegrated: %+v %v", plan, err)
	}
	if plan.Stored[a.ID].Reason != replacementOffPolicy || plan.Retained[a.ID] != "target_or_policy_recheck" || plan.Retained[b.ID] != "no_newer_scope" {
		t.Fatalf("stored and effective status: %+v", plan)
	}
	f.integrate(t, b.Head)
	writeTreeFile(t, f.dev+"/.gz-git.yaml", "branch: {integrationBranch: master}\n")
	plan, err = f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Replacements[a.ID] != b.ID {
		t.Fatalf("committed target: %+v %v", plan, err)
	}
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, a.ID, b.ID)
}

func TestQueueIntegrationRefAtIntake(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	f.git(t, f.root, "remote", "add", "origin", f.root)
	f.git(t, f.root, "config", "branch.master.remote", "origin")
	f.git(t, f.root, "config", "branch.master.merge", "refs/heads/master")
	writeTreeFile(t, f.dev+"/.gz-git.yaml", "branch: {integrationBranch: next}\n")
	in := IntakeRequest{Dir: f.dev, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	in.Head = f.commit(t, f.dev, "explicit target")
	if got := f.recorded(t, in).PendingTarget; got != developTracking {
		t.Fatalf("ci.queue_target lost precedence: %q", got)
	}
	writeTreeFile(t, f.dev+"/dva.yml", intakeConfig)
	f.store = newTestStore(t)
	in.Head = f.commit(t, f.dev, "repository target")
	if got := f.recorded(t, in).PendingTarget; got != "refs/remotes/origin/next" {
		t.Fatalf("selected %q instead of integration branch", got)
	}
	in.Head = f.commit(t, f.dev, "integrated")
	f.git(t, f.root, "update-ref", "refs/remotes/origin/next", in.Head)
	if got := f.recorded(t, in).SupersedeBranch; got != "refs/remotes/origin/next" {
		t.Fatalf("selected %q after integration", got)
	}
}

func TestQueueIntegrationPreservesRecordedTargetAndOverride(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_policy: all\n", 1)
	writeTreeFile(t, f.dev+"/dva.yml", spec)
	writeTreeFile(t, f.dev+"/.gz-git.yaml", "branch: {integrationBranch: develop}\n")
	submit := func(dir, label string) QueueRequestRecord {
		t.Helper()
		record := f.recorded
		if label == "third" {
			record = f.seedPending
		}
		return record(t, IntakeRequest{Dir: dir, Head: f.commit(t, dir, label),
			Policy: "latest-pending", QueueIntent: QueueIntent{QueuePurpose: "optional"}})
	}
	a := submit(f.dev, "first")
	b := submit(f.dev, "second")
	f.wantReplaced(t, a.ID, b.ID)
	c := submit(f.worktree(t, "topic", b.Head), "third")
	// Reconstruct the target recorded by an older submitter, before it
	// understood integrationBranch. The incoming A -> B link relies on it.
	for _, id := range []string{a.ID, b.ID, c.ID} {
		r := f.record(t, id)
		r.PendingTarget = "refs/remotes/origin/master"
		if err := f.store.writeRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	f.integrate(t, c.Head)
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t, b.ID).State != RequestPending {
		t.Fatal("reinterpreted the recorded target")
	}
	f.git(t, f.root, "update-ref", "refs/remotes/origin/master", c.Head)
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, b.ID, c.ID)
	got := f.store.ResolveSuccessor(t.Context(), a.ID)
	if got == nil || got.EffectiveResult != RequestPending || got.ResolvedRequestID != c.ID || len(got.Chain) != 3 {
		t.Fatalf("lost original link: %+v", got)
	}
}
