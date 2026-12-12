package cirun

import (
	"testing"
	"time"
)

func TestClassifyDevicePressure(t *testing.T) {
	const gib = uint64(1024 * 1024 * 1024)
	for _, tc := range []struct {
		name     string
		sample   devicePressureSample
		reason   string
		critical bool
	}{
		{"normal", devicePressureSample{diskFree: 10 * gib}, "", false},
		{"memory warning", devicePressureSample{memoryLevel: 1, diskFree: 10 * gib}, "memory pressure warning", false},
		{"memory critical", devicePressureSample{memoryLevel: 2, diskFree: 10 * gib}, "critical memory pressure", true},
		{"low disk", devicePressureSample{diskFree: 3 * gib}, "less than 5 GiB disk space available", false},
		{"memory and disk", devicePressureSample{memoryLevel: 1, diskFree: 3 * gib}, "less than 5 GiB disk space available", false},
		{"memory and processes", devicePressureSample{memoryLevel: 1, diskFree: 10 * gib, processes: 90, processLimit: 100}, "less than 10% process headroom", false},
		{"critical disk", devicePressureSample{diskFree: gib}, "less than 2 GiB disk space available", true},
		{"process warning", devicePressureSample{diskFree: 10 * gib, processes: 90, processLimit: 100}, "less than 10% process headroom", false},
		{"process critical", devicePressureSample{diskFree: 10 * gib, processes: 95, processLimit: 100}, "less than 5% process headroom", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reason, critical := classifyDevicePressure(tc.sample)
			if reason != tc.reason || critical != tc.critical {
				t.Fatalf("got %q, %v", reason, critical)
			}
		})
	}
}

func TestSwapGrowthTrackerRecoversAndIgnoresStaleSamples(t *testing.T) {
	const gib = uint64(1024 * 1024 * 1024)
	var tracker swapGrowthTracker
	start := time.Unix(1000, 0)
	for _, step := range []struct {
		seconds int
		used    uint64
		hold    bool
	}{
		{0, 10 * gib, false}, // Historic allocation alone is not a hold.
		{1, 11 * gib, false}, // Concurrent fast polls cannot erase the baseline.
		{10, 11 * gib, true},
		{20, 11 * gib, false},  // A stable sample clears the hold.
		{200, 15 * gib, false}, // A stale baseline is never used as a rate.
		{210, 14 * gib, false},
	} {
		if got := tracker.observe(start.Add(time.Duration(step.seconds)*time.Second), step.used); got != step.hold {
			t.Errorf("at %ds with %d bytes: hold = %v, want %v", step.seconds, step.used, got, step.hold)
		}
	}
}
