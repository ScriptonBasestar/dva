//go:build darwin || linux

package cirun

import (
	"math"
	"sync"
	"testing"
	"time"
)

func TestLoadComparison(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	now := kst(t, "17:00")
	p := QueueProjection{CoreShare: 4, Pressure: "clear"}
	e := RequestEstimate{Class: "light", WaitTimeout: "1m", Timeout: "15m"}
	for _, tc := range []struct {
		load  float64
		cores int
		want  string
	}{
		{1, 1, "both"}, {2, 1, "share_only"}, {3, 1, "load"}, {1, 4, "current_only"}, {1, 5, "exceeds_queue_share"},
	} {
		host := HostSample{CPUs: 8, Load5: tc.load}
		if got := p.compare(s, now, host, e, tc.cores); got != tc.want {
			t.Errorf("load %v cores %d: %q want %q", tc.load, tc.cores, got, tc.want)
		}
	}
	if s.Load.MaxLoad5PerCPU != 0.25 {
		t.Fatal("schedule changed")
	}
	e.Class = "heavy"
	if got := p.compare(s, kst(t, "08:50"), HostSample{CPUs: 8, Load5: 2}, e, 1); got != ReasonWindowBoundary {
		t.Fatal(got)
	}
}

func TestProjectionWaitAndPressure(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	now := kst(t, "17:00")
	count := 0
	host := HostSample{CPUs: 8, Load5: 2, pressureReason: sync.OnceValue(func() string { count++; return memoryWarning })}
	e := RequestEstimate{Class: "light", WaitTimeout: "1m", Timeout: "15m"}
	records := []QueueRequestRecord{
		{State: RequestPending, RequestedAt: now.Add(-time.Hour), DrainEstimate: &e},
		{State: RequestPending, Estimate: e, Attempts: 1, Reason: "timed_out", RetryQueuedAt: now.Add(-time.Minute)},
		{State: RequestPending, Estimate: e, Attempts: 2, RequestedAt: now.Add(-24 * time.Hour)},
		{State: RequestRunning, Estimate: e},
	}
	p := ProjectQueue(s, now, host, records)
	c := p.Classes["light"]
	if count != 1 || c.Outcomes["inconclusive"] != 2 || c.Outcomes[reasonTimeoutBackoff] != 1 || c.NoRecordedAttempt != 1 || c.UnknownWait != 1 || *c.OldestWaitSeconds != 3600 {
		t.Fatalf("class %+v probes %d", c, count)
	}
	host.pressureReason = nil
	if ProjectQueue(s, now, host, records).Classes["light"].Outcomes["inconclusive"] != 2 {
		t.Fatal("missing sample")
	}
	host.Load5 = math.NaN()
	if ProjectQueue(s, now, host, records) != nil {
		t.Fatal("invalid load")
	}
}
