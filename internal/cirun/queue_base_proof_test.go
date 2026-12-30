//go:build darwin || linux

package cirun

import (
	"strings"
	"testing"
)

func TestPinnedOptionalBaseProof(t *testing.T) {
	for _, optIn := range []bool{false, true} {
		f := newTargetFixture(t)
		spec := strings.Replace(intakeConfig, "ci:\n", "ci:\n  queue_target: develop\n", 1)
		if optIn {
			spec = strings.Replace(spec, "    full:\n", "    full:\n      queue_base_independent: true\n      queue_policy: latest-pending\n", 1)
		}
		writeTreeFile(t, f.dev+"/dva.yml", spec)
		commitIntakeFixture(t, f.dev, "base proof")
		base := f.commit(t, f.dev, "base")
		a := f.commit(t, f.dev, "a")
		f.integrate(t, a)
		in := IntakeRequest{Dir: f.dev, Head: a, Base: base, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
		first := f.recorded(t, in)
		in.Head, in.Base = f.commit(t, f.dev, "b"), a
		next := f.seedPending(t, in)
		f.integrate(t, in.Head)
		for _, row := range []QueueRequestRecord{first, next} {
			row.BaseIndependent = false
			if err := f.store.writeRecord(row); err != nil {
				t.Fatal(err)
			}
		}
		ctx := t.Context()
		doc, err := f.store.PreviewConsolidation(ctx)
		if err != nil || doc.Incomplete || (doc.Replacements[first.ID] == next.ID) != optIn || f.record(t, first.ID).BaseIndependent || f.record(t, next.ID).BaseIndependent {
			t.Fatalf("preview: %+v %v", doc, err)
		}
		if !optIn {
			if doc.Stored[first.ID].BaseCheck != "undeclared" {
				t.Fatal(doc.Stored[first.ID])
			}
			if err := f.store.recheckTargets(ctx); err != nil || f.record(t, first.ID).State != RequestPending {
				t.Fatalf("unproven: %v", err)
			}
			continue
		}
		if doc.Stored[first.ID].BaseCheck != "pinned" {
			t.Fatal(doc.Stored[first.ID])
		}
		if _, err := f.store.Supersede(ctx, next.ID, false); err != nil {
			t.Fatal(err)
		}
		f.wantReplaced(t, first.ID, next.ID)
		for _, row := range []QueueRequestRecord{first, next} {
			got := f.record(t, row.ID)
			if !got.BaseIndependent || got.Base != row.Base || got.Key != row.Key {
				t.Fatalf("lost binding %s", row.ID)
			}
		}
		if got := f.store.ResolveSuccessor(ctx, first.ID); got == nil || len(got.Chain) != 2 {
			t.Fatalf("unresolved: %+v", got)
		}
	}
}

func TestDeclarationAtCapacity(t *testing.T) {
	for _, changed := range []bool{false, true} {
		f := newTargetFixture(t)
		spec := strings.Replace(intakeConfig, "ci:\n", "ci:\n  queue_target: develop\n", 1)
		writeTreeFile(t, f.dev+"/dva.yml", spec)
		base := f.commit(t, f.dev, "base")
		a := f.commit(t, f.dev, "A")
		f.integrate(t, a)
		in := IntakeRequest{Dir: f.dev, Head: a, Base: base, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
		old := f.recorded(t, in)
		writeTreeFile(t, f.dev+"/dva.yml", strings.Replace(spec, "    full:\n", "    full:\n      queue_base_independent: true\n", 1))
		if changed {
			writeTreeFile(t, f.dev+"/script.sh", "echo changed\n")
		}
		commitIntakeFixture(t, f.dev, "declare")
		in.Head, in.Base = headOf(t, f.dev), a
		f.integrate(t, in.Head)
		if changed {
			wantRefusal(t, f.submit(t, in), "repository_pending_limit")
			if got := f.record(t, old.ID); got.State != RequestPending || got.BaseIndependent {
				t.Fatal(got)
			}
			continue
		}
		next := f.recorded(t, in)
		f.wantReplaced(t, old.ID, next.ID)
		got := f.record(t, old.ID)
		if !got.BaseIndependent || got.MigratedProfile != next.RequiredProfile || got.RequiredProfile != old.RequiredProfile || got.Key != old.Key {
			t.Fatal(got)
		}
		if res := f.store.ResolveSuccessor(t.Context(), old.ID); res == nil || res.ResolvedRequestID != next.ID || res.EffectiveResult != RequestPending {
			t.Fatal(res)
		}
	}
}

func TestHistoricalDeclarationOnly(t *testing.T) {
	for _, mode := range []string{"only", "script", "other-config", "unintegrated", "digest", "inherited"} {
		t.Run(mode, func(t *testing.T) {
			f := newTargetFixture(t)
			spec := strings.Replace(intakeConfig, "ci:\n", "ci:\n  queue_target: develop\n", 1)
			writeTreeFile(t, f.dev+"/dva.yml", spec)
			commitIntakeFixture(t, f.dev, "original profile")
			base := f.commit(t, f.dev, "base")
			head := f.commit(t, f.dev, "old")
			f.integrate(t, head)
			in := IntakeRequest{Dir: f.dev, Head: head, Base: base, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
			old := f.recorded(t, in)
			if mode == "inherited" {
				old.FirstQueuedAt = old.RequestedAt
				if err := f.store.writeRecord(old); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "digest" {
				old.RequiredProfile = strings.Repeat("a", 64)
				if err := f.store.writeRecord(old); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "script" {
				writeTreeFile(t, f.dev+"/nested.sh", "echo changed\n")
			}
			if mode == "other-config" {
				spec += "\n# unrelated\n"
			}
			writeTreeFile(t, f.dev+"/dva.yml", strings.Replace(spec, "    full:\n", "    full:\n      queue_base_independent: true\n", 1))
			commitIntakeFixture(t, f.dev, "declare")
			in.Head, in.Base = headOf(t, f.dev), head
			next := f.seedPending(t, in)
			if mode != "unintegrated" {
				f.integrate(t, in.Head)
			}
			ctx := t.Context()
			doc, err := f.store.PreviewConsolidation(ctx)
			if err != nil || doc.Incomplete || (doc.Replacements[old.ID] == next.ID) != (mode == "only") || f.record(t, old.ID).BaseIndependent {
				t.Fatalf("preview %+v %v", doc, err)
			}
			if err := f.store.recheckTargets(ctx); err != nil {
				t.Fatal(err)
			}
			got := f.record(t, old.ID)
			if mode != "only" {
				if got.State != RequestPending || got.MigratedProfile != "" {
					t.Fatal(got)
				}
				return
			}
			f.wantReplaced(t, old.ID, next.ID)
			if doc.Stored[old.ID].BaseCheck != "migrated" || got.Key != old.Key || got.Base != old.Base || got.RequiredProfile != old.RequiredProfile || got.MigratedProfile != next.RequiredProfile || f.store.ResolveSuccessor(ctx, old.ID) == nil {
				t.Fatal(got)
			}
		})
	}
}
