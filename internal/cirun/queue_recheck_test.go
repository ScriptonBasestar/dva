//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestRecheckIntegratedWorktrees(t *testing.T) {
	t.Parallel()
	for _, tracked := range []bool{false, true} {
		f := newTargetFixture(t)
		if tracked {
			writeTreeFile(t, filepath.Join(f.dev, ".gitignore"), "# track fixture\n")
		}
		a := f.commit(t, f.dev, "initial-task")
		first := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a})
		other := f.worktree(t, "task", a)
		b := f.commit(t, other, "two")
		second := f.seedPending(t, IntakeRequest{Dir: other, Head: b})
		f.git(t, f.root, "worktree", "remove", other)
		if err := f.store.recheckTargets(t.Context()); err != nil {
			t.Fatal(err)
		}
		if f.record(t, first.ID).State != RequestPending {
			t.Fatal("unintegrated work replaced")
		}
		f.integrate(t, b)
		if err := f.store.recheckTargets(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !tracked {
			if f.record(t, first.ID).State != RequestPending {
				t.Fatal("lost runnable predecessor after removal of ignored input")
			}
			continue
		}
		f.wantReplaced(t, first.ID, second.ID)
		rec := f.record(t, second.ID)
		tree := drainTree(t, rec)
		if _, _, skip := readDrainConfig(t.Context(), rec, tree, drainTestPolicy()); skip != nil {
			t.Fatalf("restored input: %v", skip)
		}
		if !f.record(t, second.ID).targetGroup() {
			t.Fatal("missing target promotion")
		}
	}

}

func TestPinnedEnvironmentAcrossCheckouts(t *testing.T) {
	t.Parallel()
	spec := "env_file:\n  - {path: .env.example, required: true}\n  - {path: .env}\n" + intakeConfig
	f := newIntakeFixture(t, map[string]string{"dva.yml": spec, ".env.example": "DVA_TEST_PIN=original\n", ".gitignore": ".env\n"})
	head := headOf(t, f.root)
	writeTreeFile(t, filepath.Join(f.root, ".env.example"), "DVA_TEST_PIN=other\n")
	commitIntakeFixture(t, f.root, "other")
	writeIntakeFile(t, filepath.Join(f.root, ".env"), "DVA_TEST_LOCAL=one\n")
	submitted := f.submit(t, IntakeRequest{Head: head})
	if submitted.Record == nil {
		t.Fatalf("submission: %+v", submitted)
	}
	rec := *submitted.Record
	tree := drainTree(t, rec)
	dc, _, skip := readDrainConfig(t.Context(), rec, tree, drainTestPolicy())
	if skip != nil || !slices.Contains(dc.opts.Env, "DVA_TEST_PIN=original") || !slices.Contains(dc.opts.Env, "DVA_TEST_LOCAL=one") {
		t.Fatalf("wrong mixed inputs: %v", skip)
	}
	writeIntakeFile(t, filepath.Join(f.root, ".env"), "DVA_TEST_LOCAL=two\n")
	_, _, skip = readDrainConfig(t.Context(), rec, tree, drainTestPolicy())
	wantDrainSkip(t, skip, ReasonEnvFileDrift)
}
