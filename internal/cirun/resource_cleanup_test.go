package cirun

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestObserveResourceCleanup(t *testing.T) {
	for _, tc := range []struct {
		name             string
		goneAfter        time.Duration
		alreadyUncertain bool
		wantWait         time.Duration
		wantUncertain    bool
	}{
		{"immediate", 0, false, 0, false},
		{"late reap", 25 * time.Millisecond, false, 30 * time.Millisecond, false},
		{"last observation", 250 * time.Millisecond, false, 250 * time.Millisecond, false},
		{"still present", time.Second, false, 250 * time.Millisecond, true},
		{"prior tracking failure", 10 * time.Millisecond, true, 10 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				tracker := &resourceCleanupTracker{uncertain: tc.alreadyUncertain}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				ctx = context.WithValue(ctx, resourceCleanupKey{}, tracker)
				start := time.Now()
				ctx = context.WithValue(ctx, resourceCleanupProbeKey{}, func(pid int) bool {
					if pid != 123 {
						t.Fatalf("unexpected group %d", pid)
					}
					return time.Since(start) >= tc.goneAfter
				})
				observeResourceCleanup(ctx, 123)
				if elapsed := time.Since(start); elapsed != tc.wantWait || tracker.isUncertain() != tc.wantUncertain {
					t.Fatalf("wait=%v uncertain=%v, want %v and %v", elapsed, tracker.isUncertain(), tc.wantWait, tc.wantUncertain)
				}
			})
		})
	}
}
