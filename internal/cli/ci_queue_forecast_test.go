package cli

import (
	"os"
	"slices"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestQueueForecastCountsActualResults(t *testing.T) {
	now := time.Now().UTC()
	heavy := cirun.RequestEstimate{Class: "heavy"}
	r := cirun.QueueRequestRecord{State: cirun.RequestPending, Estimate: heavy, UID: os.Getuid(), CommonDir: "/a/.git", RequestedAt: now}
	r.QueuePurpose = "optional"
	rows := []cirun.QueueRequestRecord{r, r, {State: cirun.RequestRunning, Estimate: heavy}}
	for _, state := range []string{"pass", "fail", "cancelled", "skipped", "unknown"} {
		rows = append(rows, cirun.QueueRequestRecord{State: state, Estimate: heavy, FinishedAt: now})
	}
	d := queueSummary(rows, now)
	if d.Forecast.ClearSeconds != nil || d.Forecast.Classes["heavy"].Results != 2 {
		t.Fatal(d.Forecast)
	}
	rows = append(rows, cirun.QueueRequestRecord{State: "pass", Estimate: heavy, FinishedAt: now}, cirun.QueueRequestRecord{State: "pass", Estimate: heavy, FinishedAt: now.Add(-24 * time.Hour)})
	d = queueSummary(rows, now)
	if d.Forecast.ClearSeconds == nil || *d.Forecast.ClearSeconds != 86400 || *d.Forecast.Classes["heavy"].WaitSeconds != 86400 {
		t.Fatal(d.Forecast)
	}
	for range 6 {
		rows = append(rows, r)
	}
	rows = append(rows, cirun.QueueRequestRecord{State: "pending", Estimate: cirun.RequestEstimate{Class: "light"}})
	d = queueSummary(rows, now)
	if d.Forecast.ClearSeconds != nil || d.Forecast.Classes["heavy"].WaitSeconds == nil || !slices.Contains(d.Warnings, "heavy_backlog_risk") || d.Forecast.OptionalHeavy != 8 {
		t.Fatal(d.Forecast, d.Warnings)
	}
}

func TestRetainedAvoidanceAndHolds(t *testing.T) {
	now := time.Now()
	rows := []cirun.QueueRequestRecord{
		{State: "cancelled", Reason: "expired", FinishedAt: now, Submissions: []cirun.QueueSubmission{
			{At: now, Outcome: "joined"}, {At: now, Outcome: "repeated"}, {At: now, Outcome: "recorded"}, {At: now.Add(-24 * time.Hour), Outcome: "joined"},
		}, DrainAttempts: []cirun.DrainAttempt{
			{At: now, PreclaimHold: "cpu_load"}, {At: now, PreclaimHold: "swap"}, {At: now, PreclaimHold: "device_pressure"},
			{At: now, PreclaimHold: "cpu_load", Worker: &cirun.QueueWorker{}},
		}},
		{State: "cancelled", Reason: "cancelled_by_owner", FinishedAt: now},
		{State: "cancelled", Reason: "superseded", SupersededBy: "new", FinishedAt: now},
	}
	d := retainedQueueFlow(rows, now).Day
	if d.Cancelled != 3 || d.Expired != 1 || d.OwnerCancelled != 1 || d.Superseded != 1 || d.Joined != 1 || d.Repeated != 1 || d.CPUHolds != 1 || d.PressureHolds != 1 || d.SwapHolds != 1 {
		t.Fatal(d)
	}
}
