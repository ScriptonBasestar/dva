//go:build darwin || linux

package cirun

import "testing"

func TestIntegrationDeclaration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		data, want string
		declared   bool
	}{
		{"kind: workspace", "", false},
		{"branch: {integrationBranch: release/next}", "release/next", true},
		{"branch: {integrationBranch: refs/heads/main}", "", true},
		{"branch: {integrationBranch: null}", "", true},
		{"branch: {integrationBranch: true}", "", true},
		{"branch: {integrationBranch: main, integrationBranch: next}", "", true},
		{"branch: [", "", true},
		{"kind: workspace\n---\nbranch: {integrationBranch: next}", "", true},
	} {
		if got, declared := integrationDeclaration([]byte(tc.data)); got != tc.want || declared != tc.declared {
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
	writeTreeFile(t, f.dev+"/.gz-git.yaml", "branch: {integrationBranch: develop}\n")
	commitIntakeFixture(t, f.dev, "integration separate from primary")
	legacy := func(label string) QueueRequestRecord {
		t.Helper()
		head := f.commit(t, f.dev, label)
		r := f.recorded(t, IntakeRequest{Dir: f.dev, Head: head, QueueIntent: QueueIntent{QueuePurpose: "optional"}})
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
