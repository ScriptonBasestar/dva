package cirun

import (
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
	"testing"
	"time"
)

func TestParallelLightShare(t *testing.T) {
	p := resourceadmission.Policy{MaxRunning: 3, MaxHeavy: 1, Capacity: 4, Weights: map[string]int{"heavy": 2, "light": 1}}
	if !parallelPoints(p) {
		t.Fatal("a paired light should fit")
	}
	p.Capacity = 3
	if parallelPoints(p) {
		t.Fatal("low capacity host")
	}
	p.Capacity = 6
	if !parallelPoints(p) {
		t.Fatal("three points should fit")
	}
	p.MaxRunning = 1
	if parallelPoints(p) {
		t.Fatal("running ceiling ignored")
	}
}

func TestIndependentLightChoice(t *testing.T) {
	now := time.Now()
	d := drainer{excluded: map[string]bool{"excluded": true}}
	parent := QueueRequestRecord{CommonDir: "heavy", Key: "parent"}
	makeRow := func(id string) QueueRequestRecord {
		return QueueRequestRecord{ID: id, Key: id, CommonDir: id, State: RequestPending, RequestedAt: now, Estimate: RequestEstimate{Class: "light", Timeout: "5m"}}
	}
	rows := []QueueRequestRecord{}
	for _, id := range []string{"heavy", "parent", "excluded", "large", "slow", "remote", "debounce", "old", "new"} {
		rows = append(rows, makeRow(id))
	}
	rows[3].Estimate.Cores = 3
	rows[4].Estimate.Timeout = "11m"
	rows[5].Executor = "remote"
	rows[6].QueueDebounce = time.Minute
	rows[7].RequestedAt = now.Add(-time.Hour)
	rows[8].QueuePriority = "high"
	if r := d.lightChoice(rows, parent, now, 2); r == nil || r.ID != "old" {
		t.Fatalf("wrong light candidate: %+v", r)
	}
}

func TestInheritedHeavyWaitPreventsOvertaking(t *testing.T) {
	now := time.Now()
	d := drainer{policy: resourceadmission.Policy{Weights: map[string]int{"light": 1}}}
	r := QueueRequestRecord{RequestedAt: now, Estimate: RequestEstimate{Class: "heavy", Timeout: "30m"}}
	if !d.exclusiveLongHead(r, now) {
		t.Fatal("fresh heavy should allow a short turn")
	}
	r.FirstQueuedAt = now.Add(-20 * time.Minute)
	if d.exclusiveLongHead(r, now) {
		t.Fatal("lost inherited wait")
	}
}
