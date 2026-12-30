package cirun

import (
	"testing"
	"time"
)

func TestPressureInheritsWaitAndCountsRetainedExits(t *testing.T) {
	now := time.Unix(1800000000, 0)
	rows := []QueueRequestRecord{
		{State: RequestPending, RequestedAt: now.Add(-time.Minute), FirstQueuedAt: now.Add(-25 * time.Hour)},
		{State: RequestPending, RequestedAt: now.Add(-90 * time.Minute)},
		{State: RequestPending},
		{State: RequestCancelled, RequestedAt: now.Add(-time.Minute), FinishedAt: now},
	}
	p := ObserveQueuePressure(rows, now)
	if p.GrowthHours != 2 || p.Net != 2 || p.Over24h != 1 || p.UnknownAge != 1 || len(p.Warnings) != 2 || p.Pending != 3 {
		t.Fatalf("%+v", p)
	}
	rows[1].RequestedAt = now.Add(-3 * time.Hour)
	if p = ObserveQueuePressure(rows, now); p.GrowthHours != 1 || len(p.Warnings) != 1 {
		t.Fatalf("%+v", p)
	}
}
