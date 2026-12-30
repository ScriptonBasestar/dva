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
	r := cirun.QueueRequestRecord{State: cirun.RequestPending, Estimate: heavy, UID: os.Getuid(), CommonDir: "/a/.git", Profile: "full", RequestedAt: now}
	r.QueuePurpose = "optional"
	running := r
	running.State = cirun.RequestRunning
	running.FirstClaimedAt = now.Add(-10 * time.Second)
	rows := []cirun.QueueRequestRecord{r, r, running}
	for _, state := range []string{"pass", "fail", "cancelled", "skipped", "unknown"} {
		rows = append(rows, cirun.QueueRequestRecord{State: state, Estimate: heavy, CommonDir: r.CommonDir, Profile: r.Profile, FirstClaimedAt: now.Add(-time.Minute), FinishedAt: now})
	}
	d := queueSummary(rows, now)
	if d.Forecast.ClearSeconds != nil || d.Forecast.Classes["heavy"].Results != 2 {
		t.Fatal(d.Forecast)
	}
	rows = append(rows, cirun.QueueRequestRecord{State: "pass", Estimate: heavy, CommonDir: r.CommonDir, Profile: r.Profile, FirstClaimedAt: now.Add(-2 * time.Minute), FinishedAt: now}, cirun.QueueRequestRecord{State: "pass", Estimate: heavy, FinishedAt: now.Add(-24 * time.Hour)})
	d = queueSummary(rows, now)
	if d.Forecast.ClearSeconds == nil || *d.Forecast.ClearSeconds != 170 || *d.Forecast.Classes["heavy"].WaitSeconds != 170 {
		t.Fatal(d.Forecast)
	}
	for range 6 {
		rows = append(rows, r)
	}
	rows = append(rows, cirun.QueueRequestRecord{State: "pending", Estimate: cirun.RequestEstimate{Class: "light"}})
	d = queueSummary(rows, now)
	if d.Forecast.ClearSeconds != nil || !slices.Contains(d.Warnings, "heavy_backlog_risk") || d.Forecast.OptionalHeavy != 8 {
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

func TestQueueForecastRunningOverrun(t *testing.T) {
	now := time.Now()
	r := cirun.QueueRequestRecord{Profile: "full", CommonDir: "/test", State: "pass", FirstClaimedAt: now.Add(-time.Minute), FinishedAt: now, Estimate: cirun.RequestEstimate{Class: "heavy"}}
	rows := []cirun.QueueRequestRecord{r, r, r}
	r.State = "running"
	r.FinishedAt = time.Time{}
	rows = append(rows, r)
	f := queueForecastFor(rows, now)
	if f.ClearSeconds != nil || f.Requests[0].Remaining != nil || *f.Requests[0].P90 != 60 {
		t.Fatal(f)
	}
}

func TestForecastExcludesRevertedClaim(t *testing.T) {
	now := time.Now()
	r := cirun.QueueRequestRecord{CommonDir: "repo", Profile: "full", Estimate: cirun.RequestEstimate{Class: "heavy"}, State: "pass", FirstClaimedAt: now.Add(-61 * time.Minute), FinishedAt: now, DrainAttempts: []cirun.DrainAttempt{
		{At: now.Add(-61 * time.Minute), Reason: "running"}, {At: now.Add(-60 * time.Minute), Reason: "load_high"}, {At: now.Add(-time.Minute), Reason: "running"},
	}}
	rows := []cirun.QueueRequestRecord{r, r, r}
	r.State = "running"
	r.DrainAttempts = append(r.DrainAttempts, cirun.DrainAttempt{At: now.Add(-10 * time.Second), Reason: "running"})
	f := queueForecastFor(append(rows, r), now)
	if f.ClearSeconds == nil || *f.ClearSeconds != 50 || *f.Requests[0].Median != 60 {
		t.Fatal(f)
	}
}
