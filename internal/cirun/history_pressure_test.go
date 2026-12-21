package cirun

import (
	"testing"
	"time"
)

func TestHistorySeparatesAdmissionAndRepeatedStepTimeouts(t *testing.T) {
	now := time.Now()
	wait := &AdmissionObservation{Outcome: "timed_out"}
	load := 0.0
	before := &ExecutionHost{At: now.Add(-time.Minute), Load5: &load, Memory: "normal"}
	after := &ExecutionHost{At: now, Memory: "warning"}
	runs := []Report{
		{ID: "wait", Status: "timed_out", Admission: wait},
		{ID: "execute", Status: "timed_out", Observability: &Observability{HostBefore: before, HostAfter: after}, Steps: []StepReport{
			{Name: "build", Status: "timed_out"}, {Name: "lint", Status: "timed_out", Admission: wait}}},
		{ID: "failed", Status: "failed", Steps: []StepReport{{Name: "build", Status: "timed_out"}}},
		{ID: "old", Status: "timed_out"},
	}
	for i := range runs {
		runs[i].Root = "/a"
		runs[i].Profile = "push"
		runs[i].StartedAt = now.Add(-time.Minute)
		runs[i].FinishedAt = now
	}
	s := SummarizeHistory(runs, "/a", "", "push", now, nil)
	c := s.Timeouts
	if c.ProfileAdmission != 1 || c.UnattributedRuns != 1 || c.StepAdmission["lint"] != 1 || c.Steps["build"] != 2 || len(c.Steps) != 1 {
		t.Fatalf("unexpected timeout attribution: %+v", c)
	}
	if len(s.Observations) != len(runs) {
		t.Fatalf("lost observations: %d", len(s.Observations))
	}
	for _, o := range s.Observations {
		if o.RunID == "execute" {
			if o.HostBefore != before || o.HostAfter != after {
				t.Fatalf("lost samples: %+v", o)
			}
		} else if o.HostBefore != nil || o.HostAfter != nil {
			t.Fatalf("invented samples: %+v", o)
		}
	}
}
