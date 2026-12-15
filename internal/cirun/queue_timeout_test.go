package cirun

import (
	"strings"
	"testing"
	"time"
)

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
