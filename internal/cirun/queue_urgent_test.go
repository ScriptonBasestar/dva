//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRequiredWholeTreeSuccessor(t *testing.T) {
	f := newTargetFixture(t)
	spec := strings.Replace(intakeConfig, "ci:\n", "ci:\n  queue_target: develop\n", 1)
	spec = strings.Replace(spec, "    full:\n", "    full:\n      queue_base_independent: true\n", 1)
	writeTreeFile(t, f.dev+"/dva.yml", spec)
	commitIntakeFixture(t, f.dev, "base-independent")
	base := f.commit(t, f.dev, "base")
	a := f.commit(t, f.dev, "first")
	f.integrate(t, a)
	in := IntakeRequest{Dir: f.dev, Head: a, Base: base, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	old := f.recorded(t, in)
	in.Head, in.Base = f.commit(t, f.dev, "second"), a
	f.integrate(t, in.Head)
	next := f.recorded(t, in)
	f.wantReplaced(t, old.ID, next.ID)
	if result := f.store.ResolveSuccessor(t.Context(), old.ID); result == nil || len(result.Chain) != 2 || next.Base != a {
		t.Fatalf("lost successor or base: %+v", result)
	}
	next.BaseIndependent = false
	if independentBases(old, next) {
		t.Fatal("one-sided opt-in")
	}
}

func TestUrgentYield(t *testing.T) {
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "first")
	f.integrate(t, a)
	old := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a, QueueIntent: QueueIntent{QueuePurpose: "optional"}})
	r, err := f.store.markRunning(old.ID, "lease", drainNote{}, time.Now())
	if err != nil || !canYield(r) {
		t.Fatalf("running: %v %v", err, r.ReplacementOff)
	}
	for _, protect := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) {
			r.Submissions = append(r.Submissions, QueueSubmission{Outcome: "repeated", SessionID: "other"})
		}, func(r *QueueRequestRecord) { r.QueuePurpose = "required" }, func(r *QueueRequestRecord) { r.QueuePurpose = "user" },
		func(r *QueueRequestRecord) { n := uint64(1); r.LiveJoins = &n }, func(r *QueueRequestRecord) { r.Fresh = true },
		func(r *QueueRequestRecord) { r.CoverageBaseBound = true }, func(r *QueueRequestRecord) { r.QueuePolicy = "all" },
	} {
		c := r
		protect(&c)
		if canYield(c) {
			t.Fatal("protected request eligible")
		}
	}
	b := f.commit(t, f.dev, "second")
	f.integrate(t, b)
	next := f.recorded(t, IntakeRequest{Dir: f.dev, Head: b, Priority: "urgent", ManualUrgent: true, QueueIntent: QueueIntent{QueuePurpose: "user"}})
	for _, yes := range []bool{false, true} {
		err := f.store.OfferUrgentYield(t.Context(), next.ID, func(QueueRequestRecord) bool { return yes })
		if err != nil || (f.record(t, r.ID).YieldTo == next.ID) != yes {
			t.Fatalf("yes=%v err=%v", yes, err)
		}
	}
	if f.store.beginYield(r.ID, "stale-claim", func(error) { t.Fatal("wrong claim") }) {
		t.Fatal("stale claim")
	}
	ctx, stop := watchQueueInterrupt(t.Context(), f.store, r.ID, "lease")
	defer stop()
	select {
	case <-ctx.Done():
		if !errors.Is(context.Cause(ctx), errUrgentYield) {
			t.Fatal(context.Cause(ctx))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missed yield")
	}
	if !f.record(t, r.ID).Yielding {
		t.Fatal("missing join protection")
	}
	if err := f.store.revertPending(r.ID, "deferred_for_urgent", drainNote{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := f.record(t, r.ID); got.State != RequestPending || got.Yielding || got.YieldTo != "" || got.LeaseClaim != "" || got.Attempts != 0 || got.SupersededBy != "" {
		t.Fatal("yield lost original work")
	}
}

func TestDefaultPriorityTiers(t *testing.T) {
	t.Setenv(priorityPolicyEnv, "")
	t.Setenv(queuePolicyEnv, "")
	if err := os.Unsetenv(queuePolicyEnv); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ purpose, profile, want string }{
		{"optional", "full", "low"}, {"required", "integrate", "normal"}, {"required", "dev", "high"},
	} {
		r := QueueRequestRecord{Profile: tc.profile, QueueIntent: QueueIntent{QueuePurpose: tc.purpose}}
		if err := r.setPriority("", ""); err != nil || r.QueuePriority != tc.want {
			t.Fatalf("%v: %s %v", tc, r.QueuePriority, err)
		}
	}
}

func TestUrgentJoinWinsBeforeCancellation(t *testing.T) {
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "first")
	f.integrate(t, a)
	in := IntakeRequest{Dir: f.dev, Head: a, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	old := f.recorded(t, in)
	in.Priority = "urgent"
	wantRefusal(t, f.submit(t, in), ReasonInvalidRequest)
	if f.record(t, old.ID).QueuePriority == "urgent" {
		t.Fatal("unattended promotion")
	}
	if _, err := f.store.markRunning(old.ID, "lease", drainNote{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	b := f.commit(t, f.dev, "second")
	f.integrate(t, b)
	next := f.recorded(t, IntakeRequest{Dir: f.dev, Head: b, Priority: "urgent", ManualUrgent: true, QueueIntent: QueueIntent{QueuePurpose: "user"}})
	if err := f.store.OfferUrgentYield(t.Context(), next.ID, func(QueueRequestRecord) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if f.record(t, old.ID).YieldTo != next.ID {
		t.Fatal("missing deferral request")
	}
	in.Priority = ""
	in.QueuePurpose = "required"
	joined := f.submit(t, in)
	if joined.Record == nil || joined.Record.ID != old.ID {
		t.Fatalf("join failed: %+v", joined)
	}
	if f.store.beginYield(old.ID, "lease", func(error) { t.Fatal("cancelled joined run") }) {
		t.Fatal("shared run yielded")
	}
}
