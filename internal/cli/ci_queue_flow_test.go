package cli

import (
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestRetainedQueueFlowBoundaries(t *testing.T) {
	now := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	prev := now.Add(-time.Hour)
	rows := []cirun.QueueRequestRecord{
		{RequestedAt: prev.Add(-time.Hour), FirstClaimedAt: prev, FinishedAt: now, State: cirun.RequestFail},
		{RequestedAt: prev, FirstClaimedAt: now, State: cirun.RequestRunning},
		{RequestedAt: now, FirstClaimedAt: now, FinishedAt: now, State: cirun.RequestPass},
		{RequestedAt: now.Add(time.Second), FirstClaimedAt: now, FinishedAt: prev, State: cirun.RequestUnknown},
		{FinishedAt: prev, State: cirun.RequestSkipped},
		{FinishedAt: now, State: cirun.RequestCancelled},
		{FinishedAt: now.Add(time.Second), State: cirun.RequestPass},
	}
	f := queueSummary(rows, now).Flow
	a, b := f.Last, f.Previous
	if a.Requested != 1 || a.FirstClaims != 3 || a.WaitSamples != 2 || a.P50 == nil || *a.P50 != 0 || a.P95 == nil || *a.P95 != 3600000 || a.Failed != 1 || a.Passed != 1 || a.Cancelled != 1 {
		t.Fatalf("last hour: %+v", a)
	}
	if b.Requested != 1 || b.FirstClaims != 1 || b.Skipped != 1 || b.Unknown != 1 || b.Passed != 0 || b.Failed != 0 || b.WaitSamples != 1 {
		t.Fatalf("previous hour: %+v", b)
	}
}
func TestRetainedQueueFlowMissingWait(t *testing.T) {
	now := time.Now()
	f := retainedQueueFlow([]cirun.QueueRequestRecord{{FirstClaimedAt: now}, {State: cirun.RequestPending}}, now)
	if f.Last.FirstClaims != 1 || f.Last.WaitSamples != 0 || f.Last.P50 != nil || f.Last.P95 != nil || f.Previous != (flowHour{}) {
		t.Fatalf("missing: %+v", f)
	}
}

func TestFlowDayAndCPUObservations(t *testing.T) {
	now := time.Now()
	hour := now.Add(-time.Hour)
	cpu := cirun.DrainAttempt{At: now, FirstAt: hour, PreclaimHold: "cpu_load", Count: 3}
	pending := func(attempts ...cirun.DrainAttempt) cirun.QueueRequestRecord {
		return cirun.QueueRequestRecord{State: cirun.RequestPending, DrainAttempts: attempts}
	}
	single := cirun.DrainAttempt{At: hour, PreclaimHold: "cpu_load"}
	missing := cpu
	missing.FirstAt = time.Time{}
	f := retainedQueueFlow([]cirun.QueueRequestRecord{
		pending(cpu), pending(single), pending(missing), pending(cpu, single),
		pending(cirun.DrainAttempt{Reason: "cpu_load"}),
		{State: cirun.RequestPass, FinishedAt: now.Add(-23 * time.Hour)},
		{State: cirun.RequestFail, FinishedAt: now.Add(-24 * time.Hour)},
		{State: cirun.RequestCancelled, FinishedAt: now, DrainAttempts: []cirun.DrainAttempt{cpu}},
	}, now)
	if f.Day.Passed != 1 || f.Day.Cancelled != 1 || f.Day.Failed != 0 || f.Last.Passed != 0 {
		t.Fatalf("day: %+v", f)
	}
	if f.CPU.Requests != 4 || f.CPU.Samples != 1 || f.CPU.P50 == nil || *f.CPU.P50 != 3600000 || f.CPU.P95 == nil || *f.CPU.P95 != 3600000 {
		t.Fatalf("CPU: %+v", f.CPU)
	}
}
