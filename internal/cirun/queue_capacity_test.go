//go:build darwin || linux

package cirun

import (
	"fmt"
	"sync"
	"testing"
)

func TestHeavyRepositoryCapacity(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	request := func(i int) QueueRequestRecord {
		r := testRecord(fmt.Sprint(i))
		r.Top = fmt.Sprintf("/tree/%d", i)
		r.Estimate.Class = "heavy"
		r.QueuePurpose = "optional"
		return r
	}
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			res, err := store.submit(request(i), false)
			if err != nil {
				t.Error(err)
				return
			}
			if res.NotCreated != nil && (res.NotCreated.Capacity == nil || res.NotCreated.Capacity.AutomaticRetry || len(res.NotCreated.Capacity.Conflicts) != 2) {
				t.Errorf("unexpected refusal: %+v", res.NotCreated)
			}
		})
	}
	wg.Wait()
	rows, err := store.List(false)
	if err != nil || len(rows) != 2 {
		t.Fatalf("waiting %d %v", len(rows), err)
	}
	if res, err := store.submit(rows[0], false); err != nil || res.Outcome != submitLive {
		t.Fatalf("join %+v %v", res, err)
	}
	required := request(11)
	required.QueuePurpose = "required"
	if res, err := store.submit(required, false); err != nil || res.Outcome != submitRecorded {
		t.Fatalf("required %+v %v", res, err)
	}
	backlog := rows[:1:1]
	for i := range 154 {
		other := request(i + 20)
		other.State = RequestPending
		other.CommonDir = "/other/.git"
		backlog = append(backlog, other)
	}
	refusal, _ := capacityDecision(backlog, request(12), QueueSubmission{}, nil)
	if refusal == nil || refusal.Capacity.Limit != 1 || refusal.Capacity.HostPending != 155 {
		t.Fatalf("pressure %+v", refusal)
	}
}

func TestConsolidationPreviewAndIntake(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "first")
	first := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a})
	other := f.worktree(t, "topic", a)
	b := f.commit(t, other, "second")
	second := f.recorded(t, IntakeRequest{Dir: other, Head: b})
	f.integrate(t, b)
	plan, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Before != 2 || plan.After != 1 || plan.Replacements[first.ID] != second.ID || plan.Incomplete {
		t.Fatalf("preview %+v %v", plan, err)
	}
	if f.record(t, first.ID).State != RequestPending {
		t.Fatal("preview mutated queue")
	}
	c := f.commit(t, other, "third")
	f.integrate(t, c)
	third := f.recorded(t, IntakeRequest{Dir: other, Head: c})
	f.wantReplaced(t, first.ID, third.ID)
	f.wantReplaced(t, second.ID, third.ID)
	plan, err = f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Before != 1 || plan.Saved != 0 {
		t.Fatalf("repeat %+v %v", plan, err)
	}
}
