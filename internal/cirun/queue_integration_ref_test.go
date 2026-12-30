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
