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
		next := f.recorded(t, in)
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
