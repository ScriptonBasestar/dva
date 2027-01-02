//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"fmt"
	"path/filepath"
	"testing"
)

func optionalCandidate(dir, head string) IntakeRequest {
	return IntakeRequest{Dir: dir, Head: head, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
}

func TestRecheckLeavesOneOfTenAncestors(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	rows := make([]QueueRequestRecord, 10)
	rows[0] = f.recorded(t, optionalCandidate(f.dev, f.commit(t, f.dev, "step-0")))
	for i := 1; i < len(rows); i++ {
		rows[i] = f.seedPending(t, optionalCandidate(f.dev, f.commit(t, f.dev, fmt.Sprintf("step-%d", i))))
	}
	last := rows[len(rows)-1]
	f.integrate(t, last.Head)
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.record(t, last.ID); got.State != RequestPending {
		t.Fatalf("newest request = %s %s, want pending", got.State, got.Reason)
	}
	for i, r := range rows[:len(rows)-1] {
		if got := f.record(t, r.ID); got.State != RequestCancelled || got.Reason != "superseded" {
			t.Errorf("ancestor %d = %s %s, want superseded", i, got.State, got.Reason)
			continue
		}
		got := f.store.ResolveSuccessor(t.Context(), r.ID)
		if got == nil || len(got.Chain) < 2 || got.Chain[len(got.Chain)-1] != last.ID {
			t.Errorf("ancestor %d resolution = %+v, want chain ending at %s", i, got, last.ID)
		}
	}
}

func TestOptionalBacklogSeparation(t *testing.T) {
	t.Parallel()
	// Each setup returns two requests in submission order. The second head is
	// integrated, so only the named difference keeps the first one waiting.
	for name, tc := range map[string]struct {
		reason   string
		replaced bool
		setup    func(*testing.T, targetFixture) (first, second QueueRequestRecord)
	}{
		"compatible": {"", true, func(t *testing.T, f targetFixture) (first, second QueueRequestRecord) {
			first = f.recorded(t, optionalCandidate(f.dev, f.commit(t, f.dev, "a")))
			return first, f.seedPending(t, optionalCandidate(f.dev, f.commit(t, f.dev, "b")))
		}},
		"divergent heads": {"not_ancestor", false, func(t *testing.T, f targetFixture) (first, second QueueRequestRecord) {
			left, right := f.worktree(t, "left", "develop"), f.worktree(t, "right", "develop")
			first = f.recorded(t, optionalCandidate(left, f.commit(t, left, "a")))
			return first, f.seedPending(t, optionalCandidate(right, f.commit(t, right, "b")))
		}},
		"different base": {"base_mismatch", false, func(t *testing.T, f targetFixture) (first, second QueueRequestRecord) {
			in := optionalCandidate(f.dev, f.commit(t, f.dev, "a"))
			in.Base = headOf(t, f.root)
			first = f.recorded(t, in)
			return first, f.seedPending(t, optionalCandidate(f.dev, f.commit(t, f.dev, "b")))
		}},
		"different executor": {"external", false, func(t *testing.T, f targetFixture) (first, second QueueRequestRecord) {
			first = f.recorded(t, optionalCandidate(f.dev, f.commit(t, f.dev, "a")))
			first.Executor = "worker-a"
			if err := f.store.writeRecord(first); err != nil {
				t.Fatal(err)
			}
			return first, f.seedPending(t, optionalCandidate(f.dev, f.commit(t, f.dev, "b")))
		}},
		"different environment": {"environment_mismatch", false, func(t *testing.T, f targetFixture) (first, second QueueRequestRecord) {
			first = f.recorded(t, optionalCandidate(f.dev, f.commit(t, f.dev, "a")))
			writeIntakeFile(t, filepath.Join(f.dev, ".env"), "TOKEN=two\n")
			return first, f.seedPending(t, optionalCandidate(f.dev, f.commit(t, f.dev, "b")))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newTargetFixture(t)
			first, second := tc.setup(t, f)
			f.integrate(t, second.Head)
			plan, err := f.store.PreviewConsolidation(t.Context())
			if err != nil || plan.Incomplete {
				t.Fatalf("preview %+v %v", plan, err)
			}
			if err := f.store.recheckTargets(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := f.record(t, second.ID); got.State != RequestPending {
				t.Errorf("newer request = %s %s, want pending", got.State, got.Reason)
			}
			if tc.replaced {
				if plan.Replacements[first.ID] != second.ID {
					t.Errorf("preview replacements = %v, want %s by %s", plan.Replacements, first.ID, second.ID)
				}
				f.wantReplaced(t, first.ID, second.ID)
				return
			}
			if plan.Replacements[first.ID] != "" || plan.Retained[first.ID] != tc.reason {
				t.Errorf("preview replacement %q, retained %q, want retained %q", plan.Replacements[first.ID], plan.Retained[first.ID], tc.reason)
			}
			if got := f.record(t, first.ID); got.State != RequestPending {
				t.Errorf("separated request = %s %s, want pending", got.State, got.Reason)
			}
		})
	}
}
