//go:build darwin || linux

package cirun

import (
	"math"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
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

func TestShortLightProjectionKeepsCapacityChecks(t *testing.T) {
	s := mustSchedule(t, adrSchedule).ForAsyncDrain()
	now := kst(t, "17:00")
	host := HostSample{CPUs: 8, Load5: 10, pressureReason: func() string { return "" }}
	est := RequestEstimate{Class: "light", Timeout: "10s", WaitTimeout: "1m"}
	p := QueueProjection{CoreShare: 4, ReservedCores: new(int), Pressure: "clear"}
	if got := p.compare(s, now, host, est, 1); got != "current_only" {
		t.Fatalf("current policy: %s", got)
	}
	if got := p.capacity(s, now, host, est, 1); got != "load" {
		t.Fatalf("capacity: %s", got)
	}
}

func TestLightCapacityUsesProjectedLimit(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	light := 0.6
	s.Load.MaxLightLoad5PerCPU = &light
	p := QueueProjection{CoreShare: 4, ReservedCores: new(int), Pressure: "clear"}
	e := RequestEstimate{Class: "light", WaitTimeout: "1m", Timeout: "15m"}
	host := HostSample{CPUs: 8, Load5: 4.4}
	if got := p.capacity(s, kst(t, "17:00"), host, e, 4); got != "load" {
		t.Fatalf("expected projected CPU limit to hold request, got %s", got)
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
	p := ProjectQueue(s, now, host, records, nil)
	c := p.Classes["light"]
	if count != 1 || c.Outcomes["inconclusive"] != 2 || c.Outcomes[reasonTimeoutBackoff] != 1 || c.NoRecordedAttempt != 1 || c.UnknownWait != 1 || *c.OldestWaitSeconds != 3600 {
		t.Fatalf("class %+v probes %d", c, count)
	}
	host.pressureReason = nil
	if ProjectQueue(s, now, host, records, nil).Classes["light"].Outcomes["inconclusive"] != 2 {
		t.Fatal("missing sample")
	}
	host.Load5 = math.NaN()
	if ProjectQueue(s, now, host, records, nil) != nil {
		t.Fatal("invalid load")
	}
}

func TestIndependentCapacity(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	now := kst(t, "17:00")
	e := RequestEstimate{Class: "heavy", WaitTimeout: "1m", Timeout: "15m"}
	free := 0
	p := QueueProjection{CoreShare: 4, Pressure: "clear", ReservedCores: &free}
	sample := HostSample{CPUs: 8, Load5: 3}
	if got := p.capacity(s, now, sample, e, 4); got != "fits_estimate" {
		t.Fatal(got)
	}
	sample.Load5 = 4
	if got := p.capacity(s, now, sample, e, 4); got != "load" {
		t.Fatal(got)
	}
	free = 1
	if got := p.capacity(s, now, sample, e, 4); got != "queue_busy" {
		t.Fatal(got)
	}
	p.ReservedCores = nil
	if got := p.capacity(s, now, sample, e, 4); got != "inconclusive" {
		t.Fatal(got)
	}
	if s.Load.MaxLoad5PerCPU != 0.25 {
		t.Fatal("policy changed")
	}
}

func TestQueueClaimSnapshot(t *testing.T) {
	entries := []resourceadmission.StatusEntry{{State: "waiting"}, {State: "running", Liveness: "held"}, {State: "running", Liveness: "held", Pool: "queue", Cores: 1}}
	if n := QueueReservations(entries); n == nil || *n != 1 {
		t.Fatal(n)
	}
	entries[2].State = "quarantined"
	if QueueReservations(entries) != nil {
		t.Fatal("quarantine treated as free")
	}
}

func TestPreclaimHistory(t *testing.T) {
	var h PendingHistory
	r := QueueRequestRecord{State: RequestPending, QueueIntent: QueueIntent{QueuePurpose: "required"}, DrainAttempts: []DrainAttempt{{PreclaimHold: holdFocus, Reason: focusHoldReason, Count: 3}}}
	h.Observe(&r)
	r.Attempts = 1
	h.Observe(&r)
	r.State = RequestPass
	h.Observe(&r)
	if h.BeforeClaim != 1 || h.Repeated != 1 || h.Retention["protected_purpose"] != 2 {
		t.Fatalf("%+v", h)
	}
}

func TestPendingCPUHoldRequiresExplicitEvidence(t *testing.T) {
	cpu := DrainAttempt{PreclaimHold: holdCPULoad}
	r := QueueRequestRecord{State: RequestPending, RequestedAt: time.Now(), UID: os.Getuid(),
		LiveJoins: new(uint64), QueueIntent: QueueIntent{QueuePurpose: "optional", QueueSeries: "batch"},
		DrainAttempts: []DrainAttempt{cpu, cpu}}
	var h PendingHistory
	h.Observe(&r)
	r.DrainAttempts = []DrainAttempt{cpu, {Reason: "unclassified"}}
	h.Observe(&r)
	r.DrainAttempts = []DrainAttempt{{Reason: "load"}}
	h.Observe(&r)
	r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad, Worker: &QueueWorker{}}}
	h.Observe(&r)
	r.DrainAttempts = []DrainAttempt{cpu}
	r.QueuePurpose = "user"
	h.Observe(&r)
	r.Attempts = 1
	h.Observe(&r)
	if h.CPUHold != 3 || h.CPUHoldPairCheck != 1 || h.Retention["protected_purpose"] != 2 {
		t.Fatalf("unexpected preclaim history: %+v", h)
	}
}

func TestCompanionLoadWindow(t *testing.T) {
	s := mustSchedule(t, adrSchedule).ForAsyncDrain()
	now := kst(t, "17:00")
	h := HostSample{CPUs: 20, Load5: 11, pressureReason: func() string { return "" }}
	s.Load.MaxLoad5PerCPU = 0.5
	if s.permitsCompanion(now, h) || ProjectQueue(s, now, h, nil, nil).MaxLightLoad != 0.5 {
		t.Fatal("missing light override must inherit the default")
	}
	light := 0.6
	s.Load.MaxLightLoad5PerCPU = &light
	p := ProjectQueue(s, now, h, nil, nil)
	if p.MaxLoad != 0.5 || p.MaxLightLoad != light || !s.permitsCompanion(now, h) || s.Gate(now, true, 0, h).Start {
		t.Fatalf("only light should fit between the reported limits: %+v", p)
	}
	if s.permitsCompanion(kst(t, "10:00"), h) {
		t.Fatal("companion in focus")
	}
	s.Load.AllowLightPressureRecovery = true
	for name, change := range map[string]func(*HostSample){
		"at light limit": func(h *HostSample) { h.Load5 = 12 },
		"unknown load":   func(h *HostSample) { h.Load5 = math.NaN() },
		"unreadable":     func(h *HostSample) { h.Err = os.ErrInvalid },
		"swap recovery":  func(h *HostSample) { h.SwapUsed = s.Load.MaxSwapUsedBytes },
		"warning":        func(h *HostSample) { h.pressureReason = func() string { return memoryWarning } },
	} {
		sample := h
		change(&sample)
		if s.permitsCompanion(now, sample) {
			t.Errorf("unexpected companion on %s", name)
		}
	}
}
