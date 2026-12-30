//go:build linux || darwin

package cirun

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestLinkedUserRetry(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"canceled", "failed"} {
		t.Run(status, func(t *testing.T) {
			f := coverageFixture(t)
			ctx := t.Context()
			submit := func(label string) QueueRequestRecord {
				head := f.commit(t, f.dev, label)
				return f.recorded(t, IntakeRequest{Dir: f.dev, Head: head, Profile: "full", QueueIntent: QueueIntent{QueuePurpose: "user"}})
			}
			a := submit("initial")
			f.integrate(t, a.Head)
			_, proof, ok := evidenceProfile(a, queuedConfig(ctx, a))
			if !ok {
				t.Fatal("missing source profile")
			}
			a.Attempts = 1
			a.FirstClaimedAt = a.RequestedAt.Add(time.Millisecond)
			a.Reason = status
			if status == "failed" {
				a.State = RequestFail
				a.FinishedAt = a.FirstClaimedAt.Add(time.Millisecond)
			} else {
				a.RetryQueuedAt = a.FirstClaimedAt.Add(time.Millisecond)
			}
			replayReceipt(t, f, &a, status, proof.Profile, "a")
			_, oldKey, err := f.store.GetBound(a.ID)
			if err != nil {
				t.Fatal(err)
			}
			b := submit("integrated")
			link := func() error { return f.store.LinkUserRetry(ctx, a.ID, b.ID) }
			if link() == nil {
				t.Fatal("accepted outside target")
			}
			f.integrate(t, b.Head)
			save := func(r QueueRequestRecord) {
				t.Helper()
				if err := f.store.writeRecord(r); err != nil {
					t.Fatal(err)
				}
			}
			for _, change := range []func(*QueueRequestRecord){
				func(r *QueueRequestRecord) { r.Fresh = true }, func(r *QueueRequestRecord) { r.State = RequestRunning },
				func(r *QueueRequestRecord) { r.QueuePurpose = "required" }, func(r *QueueRequestRecord) { r.Profile = "narrow" },
				func(r *QueueRequestRecord) { r.LiveJoins = nil }, func(r *QueueRequestRecord) { r.StagedTree = r.Head },
			} {
				wrong := b
				change(&wrong)
				save(wrong)
				if link() == nil {
					t.Fatal("accepted mismatched retry")
				}
			}
			save(b)
			if got := f.store.ResolveSuccessor(ctx, a.ID); got != nil {
				t.Fatal("implicit link")
			}
			if err := link(); err != nil {
				t.Fatal(err)
			}
			if link() == nil {
				t.Fatal("accepted duplicate")
			}
			old, key, err := f.store.GetBound(a.ID)
			if err != nil || old.Receipt != a.Receipt || old.Attempts != 1 {
				t.Fatal("lost history")
			}
			if status == "failed" {
				if key != oldKey || old.State != RequestFail || !old.HasSuccessorLookup() {
					t.Fatal("rewrote failure")
				}
				if got, err := f.store.Result(a.ID); err != nil || got.Outcome != "failed" {
					t.Fatal("lost direct failure")
				}
			} else if old.ReplacementID() != b.ID {
				t.Fatal("retry still pending")
			}
			check := func(state string) {
				t.Helper()
				got := f.store.ResolveSuccessor(ctx, a.ID)
				if got == nil || got.EffectiveResult != state || got.Satisfied != (state == RequestPass) || state != "unresolved" && got.ResolvedRequestID != b.ID {
					t.Fatalf("expected %s, got %+v", state, got)
				}
			}
			check(RequestPending)
			b, err = f.store.Get(b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if b.canJoinFlight(drainNote{}) {
				t.Fatal("joined instead of producing bound receipt")
			}
			stale, err := f.store.recordResult(b.ID, drainResult{State: RequestPass, Reason: ReasonJoined}, 3, time.Now())
			if err != nil || stale.State != RequestPending {
				t.Fatal("accepted stale join")
			}
			// A second interruption or failure must not sever the original key.
			b.FirstClaimedAt = b.RequestedAt.Add(time.Millisecond)
			b.Attempts, b.Reason = 1, status
			if status == "failed" {
				b.State, b.FinishedAt = RequestFail, b.FirstClaimedAt.Add(time.Millisecond)
			} else {
				b.RetryQueuedAt = b.FirstClaimedAt.Add(time.Millisecond)
			}
			replayReceipt(t, f, &b, status, proof.Profile, "c")
			last := submit("another integrated change")
			f.integrate(t, last.Head)
			if err := f.store.LinkUserRetry(ctx, b.ID, last.ID); err != nil {
				t.Fatal(err)
			}
			b, err = f.store.Get(last.ID)
			if err != nil {
				t.Fatal(err)
			}
			check(RequestPending)
			rows, err := f.store.List(true)
			if err != nil || !retainSuccessors(rows, time.Now().Add(time.Hour))[a.ID] {
				t.Fatal("lost older key while successor pending")
			}
			b.State = RequestRunning
			save(b)
			check(RequestRunning)
			b.State, b.Attempts = RequestPass, 1
			replayReceipt(t, f, &b, "succeeded", proof.Profile, "b")
			check("unresolved")
			data, err := os.ReadFile(b.Receipt)
			if err != nil {
				t.Fatal(err)
			}
			var report Report
			if err := json.Unmarshal(data, &report); err != nil {
				t.Fatal(err)
			}
			report.Steps = []StepReport{{Name: "unit", Status: "succeeded"}, {Name: "extra", Status: "succeeded"}}
			data, err = json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(b.Receipt, data, 0600); err != nil {
				t.Fatal(err)
			}
			check(RequestPass)
		})
	}
}
