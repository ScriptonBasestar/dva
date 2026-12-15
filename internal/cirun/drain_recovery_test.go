//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"
)

func TestHeavyRecoveryRequiresStableLiveSamples(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	start := kst(t, "03:00")
	ok := func() string { return "" }
	host := HostSample{CPUs: 4, SwapUsed: 20, pressureReason: ok}
	for name, bad := range map[string]HostSample{
		"missing":    {CPUs: 4},
		"unreadable": {Err: errors.New("sample"), pressureReason: ok},
		"pressure":   {CPUs: 4, pressureReason: func() string { return memoryWarning }},
		"ceiling":    {CPUs: 4, SwapUsed: s.Load.MaxSwapUsedBytes, pressureReason: ok},
	} {
		var r recoverySamples
		if r.observe(s, start, host) || r.observe(s, start.Add(5*time.Second), bad) || r.observe(s, start.Add(10*time.Second), host) || !r.observe(s, start.Add(15*time.Second), host) {
			t.Fatalf("%s: missing fresh consecutive samples", name)
		}
	}
	var r recoverySamples
	r.observe(s, start, host)
	host.SwapUsed++
	if r.observe(s, start.Add(10*time.Second), host) || r.observe(s, start.Add(11*time.Second), host) || r.observe(s, kst(t, "10:00"), host) {
		t.Fatal("growth, short interval or focus window allowed")
	}
	host.pressureReason = func() string { return memoryWarning }
	if s.Gate(start, true, time.Minute, host).Start || !s.Gate(start, false, time.Minute, host).Start {
		t.Fatal("live pressure must hold heavy work without blocking light below the ceiling")
	}
}

func TestLoadRecoveryEligibility(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	d := drainer{sched: s, excluded: map[string]bool{"excluded": true}}
	now := kst(t, "16:30")
	host := HostSample{CPUs: 4, Load5: 2, SwapUsed: 20, pressureReason: func() string { return "" }}
	pending := []QueueRequestRecord{{ID: "request", State: RequestPending}}
	if !d.canRecheckLoad(now, host, pending) {
		t.Fatal("healthy host with high CPU load and pending work should be rechecked")
	}
	badHosts := map[string]HostSample{
		"error":    {Err: errors.New("sample"), CPUs: 4, Load5: 2, pressureReason: host.pressureReason},
		"cpu":      {CPUs: 0, Load5: 2, pressureReason: host.pressureReason},
		"swap":     {CPUs: 4, Load5: 2, SwapUsed: s.Load.MaxSwapUsedBytes, pressureReason: host.pressureReason},
		"pressure": {CPUs: 4, Load5: 2, pressureReason: func() string { return memoryWarning }},
		"no probe": {CPUs: 4, Load5: 2},
		"nan":      {CPUs: 4, Load5: math.NaN(), pressureReason: host.pressureReason},
		"infinite": {CPUs: 4, Load5: math.Inf(1), pressureReason: host.pressureReason},
		"negative": {CPUs: 4, Load5: -1, pressureReason: host.pressureReason},
		"healthy":  {CPUs: 4, Load5: 0, pressureReason: host.pressureReason},
	}
	for name, bad := range badHosts {
		if d.canRecheckLoad(now, bad, pending) {
			t.Errorf("%s host was eligible", name)
		}
	}
	if d.canRecheckLoad(now, host, nil) ||
		d.canRecheckLoad(now, host, []QueueRequestRecord{{ID: "excluded", State: RequestPending}}) ||
		d.canRecheckLoad(now, host, []QueueRequestRecord{{ID: "done", State: RequestPass}}) ||
		d.canRecheckLoad(kst(t, "03:00"), host, pending) {
		t.Fatal("empty, excluded, finished, or wrong-window work was eligible")
	}
}

func TestLoadRecoveryRequiresStableSamples(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	now := kst(t, "16:30")
	host := HostSample{CPUs: 4, Load5: 0.2, SwapUsed: 20, pressureReason: func() string { return "" }}
	var samples recoverySamples
	if samples.observe(s, now, host) || !samples.observe(s, now.Add(5*time.Second), host) {
		t.Fatal("two stable samples should be required")
	}
	host.Load5 = math.NaN()
	if samples.observe(s, now.Add(10*time.Second), host) {
		t.Fatal("invalid load must reset samples")
	}
	host.Load5 = 0.2
	if samples.observe(s, now.Add(15*time.Second), host) {
		t.Fatal("recovery must reestablish two fresh samples")
	}
}

func TestDrainRecoveryCancelled(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	d := drainer{sched: s}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if d.recoverPressure(ctx, modeOpen) {
		t.Fatal("cancelled recovery restarted selection")
	}
}
