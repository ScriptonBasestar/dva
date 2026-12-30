//go:build darwin || linux

package cirun

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestOverdueIdleAndTurn(t *testing.T) {
	now := time.Now()
	old := QueueRequestRecord{ID: "old", State: RequestPending, QueueIntent: QueueIntent{QueuePurpose: "optional"}, RequestedAt: now.Add(-2 * time.Hour), FirstQueuedAt: now.Add(-24 * time.Hour), UID: os.Getuid(), CommonDir: "repo", Head: "abc", ReplacementOff: replacementOffPolicy, LiveJoins: new(uint64), Estimate: RequestEstimate{Class: "heavy", Timeout: "5m", WaitTimeout: "1m"}}
	old.recordDecision(now.Add(-time.Minute), "load", "", nil, holdCPULoad)
	if !idleEligible(old, now) || idleEligible(old, now.Add(-time.Second)) {
		t.Fatal("legacy age boundary")
	}
	series := old
	series.QueueSeries = "batch"
	series.QueuePolicy = "latest-pending"
	series.ReplacementOff = ""
	if !idleEligible(series, now) {
		t.Fatal("series excluded")
	}
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.Fresh = true }, func(r *QueueRequestRecord) { r.UID++ },
		func(r *QueueRequestRecord) { r.LiveJoins = nil }, func(r *QueueRequestRecord) { r.Attempts++ },
		func(r *QueueRequestRecord) { r.ReplacementOff = replacementOffWaitHandoff },
		func(r *QueueRequestRecord) { r.QueuePolicy = "all" },
	} {
		r := old
		change(&r)
		if idleEligible(r, now) {
			t.Fatal("unsafe idle")
		}
	}
	newer := old
	newer.ID = "new"
	newer.CommonDir = "other"
	newer.FirstQueuedAt = now.Add(-24*time.Hour + time.Minute)
	newer.QueuePurpose = "required"
	if got := orderPendingAt([]QueueRequestRecord{newer, old}, now.Add(-48*time.Hour), now); got[0].ID != "old" {
		t.Fatalf("order: %v", got)
	}
}

func TestOptionalRetentionAndBase(t *testing.T) {
	now := time.Now()
	a := QueueRequestRecord{State: RequestPending, QueueIntent: QueueIntent{QueuePurpose: "optional"}, RequestedAt: now.Add(-time.Minute), UID: os.Getuid(), Head: "a", Base: "1", QueuePolicy: "latest-pending", SupersedeBranch: developTracking, LiveJoins: new(uint64)}
	b := a
	b.Head, b.Base, b.RequestedAt = "b", "2", now
	got := OptionalRetention([]QueueRequestRecord{a, b})
	if got["base_mismatch"] != 1 || got["no_newer_scope"] != 1 {
		t.Fatal(got)
	}
	b.BaseIndependent = true
	if a.sameReplacementScope(b) {
		t.Fatal("single opt-in")
	}
	a.BaseIndependent = true
	if !a.sameReplacementScope(b) {
		t.Fatal("both opt in")
	}
	b.QueuePurpose = "required"
	if a.sameReplacementScope(b) {
		t.Fatal("protected")
	}
}

func TestIndependentOptionalIntake(t *testing.T) {
	f := newTargetFixture(t)
	spec := strings.Replace(intakeConfig, "ci:\n", "ci:\n  queue_target: develop\n", 1)
	spec = strings.Replace(spec, "    full:\n", "    full:\n      queue_base_independent: true\n      queue_policy: latest-pending\n", 1)
	writeTreeFile(t, f.dev+"/dva.yml", spec)
	commitIntakeFixture(t, f.dev, "base-independent")
	base := f.commit(t, f.dev, "base")
	a := f.commit(t, f.dev, "first")
	f.integrate(t, a)
	in := IntakeRequest{Dir: f.dev, Head: a, Base: base, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	old := f.recorded(t, in)
	in.Head, in.Base = f.commit(t, f.dev, "second"), a
	f.integrate(t, in.Head)
	next := f.recorded(t, in)
	if !old.BaseIndependent || !next.BaseIndependent || next.Base != a {
		t.Fatal("lost pinned scope")
	}
	f.wantReplaced(t, old.ID, next.ID)
	if result := f.store.ResolveSuccessor(t.Context(), old.ID); result == nil || len(result.Chain) != 2 {
		t.Fatalf("chain: %+v", result)
	}
}

func TestManualAndScheduledIndependentBase(t *testing.T) {
	for _, manual := range []bool{true, false} {
		f := newTargetFixture(t)
		base := f.commit(t, f.dev, "base")
		a := f.commit(t, f.dev, "a")
		f.integrate(t, a)
		in := IntakeRequest{Dir: f.dev, Head: a, Base: base, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
		first := f.recorded(t, in)
		in.Head, in.Base = f.commit(t, f.dev, "b"), a
		second := f.seedPending(t, in)
		f.integrate(t, in.Head)
		for _, row := range []QueueRequestRecord{first, second} {
			row.BaseIndependent = true
			if err := f.store.writeRecord(row); err != nil {
				t.Fatal(err)
			}
		}
		if manual {
			if _, err := f.store.Supersede(t.Context(), second.ID, false); err != nil {
				t.Fatal(err)
			}
		} else if err := f.store.recheckTargets(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.wantReplaced(t, first.ID, second.ID)
	}
}
