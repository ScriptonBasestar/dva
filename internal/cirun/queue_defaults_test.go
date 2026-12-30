//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"strings"
	"testing"
)

func TestQueueDefaultPolicy(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, purpose, settings, policy string
		implicit, latest                bool
	}{
		{"required", "required", "", "", false, true},
		{"current", "required", "", "", true, true},
		{"optional", "optional", "", "", false, true},
		{"verification", "required", "purpose: verification", "", false, true},
		{"integration", "optional", "purpose: integration", "", false, true},
		{"keep", "required", "", "all", false, false},
		{"keep-optional", "optional", "", "all", false, false},
		{"profile", "required", "queue_required_policy: all", "", false, false},
		{"common", "required", "queue_policy: all", "", false, false},
		{"legacy", "required", "queue_supersede_pending: false", "", false, false},
		{"specific", "required", "queue_required_policy: all", "latest-pending", false, true},
		{"user", "user", "", "", false, false},
		{"release", "required", "purpose: release", "", false, false},
		{"optional-release", "optional", "purpose: release", "", false, false},
		{"no-expiry", "optional", "purpose: feedback\n      queue_expire_after: 1h", "all", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      "+tc.settings+"\n", 1)
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			in := IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: tc.purpose}, Policy: tc.policy, CheckDirty: true}
			var first string
			for _, label := range []string{"one", "two"} {
				writeTreeFile(t, f.root+"/input", label)
				commitIntakeFixture(t, f.root, label)
				if !tc.implicit {
					in.Head = headOf(t, f.root)
				}
				result := f.submit(t, in)
				if first != "" && tc.purpose == "optional" && !tc.latest {
					wantRefusal(t, result, "repository_pending_limit")
					if prior, err := f.store.Get(first); err != nil || prior.State != RequestPending {
						t.Fatal(prior, err)
					}
					continue
				}
				r := result.Record
				if r == nil || r.QueuePurpose != tc.purpose || r.replacementEnabled() != tc.latest || (r.QueuePolicy == "latest-pending") != tc.latest || r.QueueExpireAfter != "" {
					t.Fatalf("intake: %+v, record: %+v", result, r)
				}
				if first == "" {
					first = r.ID
					continue
				}
				old, err := f.store.Get(first)
				if err != nil || tc.latest && old.ReplacementID() != r.ID || !tc.latest && old.State != RequestPending {
					t.Fatalf("prior: %+v %v", old, err)
				}
			}
		})
	}
}

func TestQueueDefaultTarget(t *testing.T) {
	t.Parallel()
	for _, purpose := range []string{"required", "optional"} {
		t.Run(purpose, func(t *testing.T) {
			f := newTargetFixture(t)
			writeTreeFile(t, f.dev+"/dva.yml", intakeConfig)
			commitIntakeFixture(t, f.dev, "no queue settings")
			f.git(t, f.root, "remote", "add", "origin", f.root)
			f.git(t, f.root, "config", "branch.master.remote", "origin")
			f.git(t, f.root, "config", "branch.master.merge", "refs/heads/master")

			submit := func(dir, label string) QueueRequestRecord {
				h := f.commit(t, dir, label)
				in := IntakeRequest{Dir: dir, Head: h, QueueIntent: QueueIntent{QueuePurpose: purpose}}
				if purpose == "optional" && label == "third" {
					return f.seedPending(t, in)
				}
				return f.recorded(t, in)
			}
			a := submit(f.dev, "first")
			b := submit(f.dev, "second")
			f.wantReplaced(t, a.ID, b.ID)
			other := f.worktree(t, "topic", b.Head)
			c := submit(other, "third")
			const tracking = "refs/remotes/origin/master"
			if b.PendingTarget != tracking || c.PendingTarget != tracking {
				t.Fatalf("tracking %q %q", b.PendingTarget, c.PendingTarget)
			}
			if err := f.store.recheckTargets(t.Context()); err != nil {
				t.Fatal(err)
			}
			if f.record(t, b.ID).State != RequestPending {
				t.Fatal("crossed worktrees before integration")
			}
			f.git(t, f.root, "update-ref", tracking, c.Head)
			if err := f.store.recheckTargets(t.Context()); err != nil {
				t.Fatal(err)
			}
			f.wantReplaced(t, b.ID, c.ID)
			got := f.store.ResolveSuccessor(t.Context(), a.ID)
			if got == nil || got.EffectiveResult != RequestPending || got.ResolvedRequestID != c.ID || len(got.Chain) != 3 {
				t.Fatalf("lost original ID: %+v", got)
			}
			f.git(t, f.root, "config", "branch.master.merge", "refs/heads/other")
			if primaryQueueTarget(t.Context(), c.CommonDir) != "" {
				t.Fatal("mismatched tracking branch")
			}
		})
	}
}
