package cirun

import (
	"strings"
	"testing"
	"time"
)

func TestTimeoutRetrySpacing(t *testing.T) {
	now := time.Now().UTC()
	rec := QueueRequestRecord{State: RequestPending, Attempts: 1, Reason: "timed_out", RetryQueuedAt: now,
		Estimate: RequestEstimate{Timeout: "10m"}, DrainEstimate: &RequestEstimate{Timeout: "4m"}}
	if got := rec.timeoutRetryAt(now); !got.Equal(now.Add(2 * time.Minute)) {
		t.Fatalf("first retry: %s", got)
	}
	rec.Attempts = 2
	d := drainer{}
	end := now.Add(4 * time.Minute)
	for _, at := range []time.Time{now, end.Add(-time.Nanosecond)} {
		if got := d.recordDecision(rec, rec.EffectiveEstimate(), at, HostSample{}); got != reasonTimeoutBackoff {
			t.Fatalf("premature retry: %s", got)
		}
	}
	if got := d.recordDecision(rec, rec.EffectiveEstimate(), end, HostSample{}); got != "limit_unknown" {
		t.Fatalf("did not resume normal evaluation: %s", got)
	}
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.QueuePurpose = "required" },
		func(r *QueueRequestRecord) { r.QueuePurpose = "user" },
		func(r *QueueRequestRecord) { r.LiveJoins = new(uint64); *r.LiveJoins = 1 },
		func(r *QueueRequestRecord) { r.Fresh = true },
		func(r *QueueRequestRecord) { r.Reason = "drain_lost" },
		func(r *QueueRequestRecord) { r.RetryQueuedAt = now.Add(time.Minute) },
		func(r *QueueRequestRecord) { r.RetryQueuedAt = time.Time{} },
		func(r *QueueRequestRecord) { r.DrainEstimate = &RequestEstimate{Timeout: "invalid"} },
	} {
		other := rec
		change(&other)
		if !other.timeoutRetryAt(now).IsZero() {
			t.Fatalf("unexpected delay: %+v", other)
		}
	}
}

func TestOptionalTimeoutRetryBoundary(t *testing.T) {
	now := time.Now().UTC()
	zero, one := uint64(0), uint64(1)
	for _, tc := range []struct {
		name, purpose string
		joins         *uint64
		next          string
		terminal      bool
	}{
		{"same steps", "optional", &zero, "a", true},
		{"different steps", "optional", &zero, "b", false},
		{"no step evidence", "optional", &zero, "", false},
		{"joined", "optional", &one, "a", false},
		{"missing join history", "optional", nil, "a", false},
		{"legacy", "", &zero, "a", false},
		{"user", "user", &zero, "a", false},
		{"required", "required", &zero, "a", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := QueueRequestRecord{LiveJoins: tc.joins}
			r.QueuePurpose = tc.purpose
			res := drainResult{State: RequestUnknown, Reason: "timed_out", Receipt: "first", TimeoutSteps: "a", Counted: true}
			applyResult(&r, res, 3, now)
			if r.State != RequestPending || r.Attempts != 1 {
				t.Fatal(r)
			}
			res.Receipt, res.TimeoutSteps = "second", tc.next
			applyResult(&r, res, 3, now.Add(time.Minute))
			if r.Attempts != 2 || r.Receipt != "second" || r.Reason != "timed_out" {
				t.Fatal(r)
			}
			if tc.terminal {
				if r.State != RequestUnknown || r.FinishedAt.IsZero() || !strings.Contains(r.DrainAttempts[len(r.DrainAttempts)-1].Detail, "retry stopped") {
					t.Fatal(r)
				}
			} else if r.State != RequestPending || !r.FinishedAt.IsZero() {
				t.Fatal(r)
			}
		})
	}
}

func TestTimeoutSignatureUsesNamesNotDurations(t *testing.T) {
	d := drainer{}
	first := StepReport{Name: "build", Status: "timed_out", Duration: time.Second}
	second := StepReport{Name: "check", Status: "timed_out", Duration: 2 * time.Second}
	signature := func(steps ...StepReport) string {
		return d.runResult(Report{Status: "timed_out", Steps: steps}, nil, drainNote{}).TimeoutSteps
	}
	key := signature(first, second)
	first.Duration = time.Minute
	if key == "" || signature(second, first) != key || signature(first) == key || signature() != "" {
		t.Fatal("incorrect step signature")
	}
}
