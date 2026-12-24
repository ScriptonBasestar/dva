package cirun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These assertions concern individual step artifacts, not whole-run receipts or
// authorization to integrate a candidate into the target branch.
func TestRepositoryStepReuseAfterTargetRebase(t *testing.T) {
	t.Parallel()
	for _, targetDependent := range []bool{false, true} {
		name := "independent"
		if targetDependent {
			name = "declares-base"
		}
		t.Run(name, func(t *testing.T) {
			root, candidate, step, opts := repositoryFixture(t)
			if targetDependent {
				step.Reuse.Environment = []string{"DVA_BASE"}
			}
			oldBase, err := gitOutput(context.Background(), root, "rev-parse", "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			opts.Env = append(opts.Env, "DVA_BASE="+strings.TrimSpace(string(oldBase)))
			opts.Profile = profile(step)
			assertRun := func(want string) {
				t.Helper()
				r, err := Run(context.Background(), opts)
				if err != nil || len(r.Steps) != 1 || r.Steps[0].Reuse == nil || r.Steps[0].Reuse.Disposition != want {
					t.Fatalf("want %s, report=%+v err=%v", want, r.Steps, err)
				}
			}
			opts.Root = candidate
			writeTestFile(t, filepath.Join(candidate, "candidate.txt"), "candidate")
			commitAll(t, candidate)
			assertRun("executed")
			writeTestFile(t, filepath.Join(root, "target.txt"), "target")
			newBase := commitAll(t, root)
			if err := runGit(candidate, "-c", "user.name=ci", "-c", "user.email=ci@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "rebase", newBase); err != nil {
				t.Fatal(err)
			}
			opts.Env[len(opts.Env)-1] = "DVA_BASE=" + newBase
			want := "reused"
			if targetDependent {
				want = "executed"
			}
			assertRun(want)
			writeTestFile(t, filepath.Join(candidate, "source", "a"), "changed")
			assertRun("executed")
			opts.Fresh = true
			assertRun("bypassed")
			if _, err := os.Stat(filepath.Join(candidate, "artifact")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
