//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"errors"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestQueueSummaryClassGates(t *testing.T) {
	withWindowSeams(t, windowKST(t, "10:00"), cirun.HostSample{CPUs: 8})
	t.Setenv(cirun.ScheduleEnv, writeWindowFile(t, "schedule.json", windowSchedule))
	t.Setenv("DVA_RESOURCE_POLICY", writeWindowFile(t, "policy.json", windowPolicy))
	g := observeQueueHost(t.Context(), nil)
	if g.Status != "open" || g.Classes["light"].Status != "open" || g.Classes["heavy"].Status != "held" || g.Classes["heavy"].Reason != "focus" {
		t.Fatalf("focus: %+v", g)
	}
	queueWindowNow = func() time.Time { return windowKST(t, "03:00") }
	queueWindowSample = func() cirun.HostSample { return cirun.HostSample{CPUs: 8, SwapUsed: 8589934592} }
	g = observeQueueHost(t.Context(), nil)
	for _, class := range []string{"light", "heavy"} {
		if g.Classes[class].Reason != "swap_limit" {
			t.Fatalf("swap: %+v", g)
		}
	}
	queueWindowSample = func() cirun.HostSample { return cirun.HostSample{Err: errors.New("private")} }
	if g = observeQueueHost(t.Context(), nil); g.Status != "unavailable" || g.Classes != nil {
		t.Fatalf("probe error: %+v", g)
	}
}
