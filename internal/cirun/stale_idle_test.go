//go:build darwin || linux

package cirun

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestIdleOptionalBranch(t *testing.T) {
	now := time.Now()
	r := QueueRequestRecord{State: RequestPending, QueueIntent: QueueIntent{QueuePurpose: "optional"},
		RequestedAt: now.Add(-time.Hour), UID: os.Getuid(), SupersedeBranch: "refs/heads/develop", QueuePolicy: "latest-pending",
		LiveJoins: new(uint64), Estimate: RequestEstimate{Class: "heavy", Timeout: "47m", WaitTimeout: "5m"}}
	r.recordDecision(now.Add(-time.Minute), "load", "", nil, holdCPULoad)
	if !idleEligible(r, now) || idleEligible(r, now.Add(-time.Second)) {
		t.Fatal("optional age boundary")
	}
	joined := uint64(1)
	for _, change := range []func(*QueueRequestRecord){
		func(v *QueueRequestRecord) { v.LiveJoins = nil }, func(v *QueueRequestRecord) { v.LiveJoins = &joined },
		func(v *QueueRequestRecord) { v.Fresh = true }, func(v *QueueRequestRecord) { v.Attempts = 1 },
		func(v *QueueRequestRecord) { v.FirstClaimedAt = now }, func(v *QueueRequestRecord) { v.QueuePolicy = "" },
		func(v *QueueRequestRecord) { v.SupersedeBranch = "" }, func(v *QueueRequestRecord) { v.UID++ },
		func(v *QueueRequestRecord) { v.FederationScope = "other" }, func(v *QueueRequestRecord) { v.QueueSeries = "x" },
	} {
		v := r
		change(&v)
		if idleEligible(v, now) {
			t.Fatal("ineligible optional request")
		}
	}
}

func TestInputDriftRetryBudget(t *testing.T) {
	now := time.Now()
	for _, purpose := range []string{"required", "user", "optional"} {
		r := QueueRequestRecord{QueueIntent: QueueIntent{QueuePurpose: purpose}}
		d := drainer{}
		result := d.runResult(Report{Status: "stale", Error: "ci inputs changed during run"}, nil, drainNote{})
		result.Receipt = "first.json"
		applyResult(&r, result, 3, now)
		if r.State != RequestPending || r.Attempts != 1 {
			t.Fatal("first retry lost")
		}
		r.recordDecision(now.Add(time.Second), RequestRunning, "", nil, "")
		result.Receipt = "second.json"
		for _, change := range []func(*drainResult){func(v *drainResult) { v.InputDrift = false }, func(v *drainResult) { v.Receipt = "" }, func(v *drainResult) { v.Receipt = "first.json" }} {
			v := result
			change(&v)
			if repeatedDrift(&r, v) {
				t.Fatal("ambiguous retry stopped")
			}
		}
		applyResult(&r, result, 3, now.Add(time.Minute))
		if r.State != RequestUnknown || r.Attempts != 2 || r.FinishedAt.IsZero() || r.Receipt != "second.json" || !strings.Contains(r.DrainAttempts[len(r.DrainAttempts)-1].Detail, "retry stopped") {
			t.Fatalf("missing terminal drift evidence: %+v", r)
		}
	}
}
