//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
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

func TestDrainRecoveryCancelled(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	d := drainer{sched: s}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if d.recoverPressure(ctx) {
		t.Fatal("cancelled recovery restarted selection")
	}
}
