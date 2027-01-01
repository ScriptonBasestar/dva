package cirun

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestMetricSamples(t *testing.T) {
	t.Parallel()
	at := time.UnixMilli(1_800_000_000_123)
	wait, execution := "1.5s", "1m0s"
	got := metricSamples(Report{
		ID: "private-id", Root: "/private/path", Error: "private error", Profile: "full", Status: "failed",
		FinishedAt: at, Duration: 61500 * time.Millisecond,
		Admission:     &AdmissionObservation{WaitDuration: &wait, ExecutionDuration: &execution},
		Observability: &Observability{RepositoryLocalID: strings.Repeat("a", 64), RepositoryName: "dva", Host: "mac"},
		Steps: []StepReport{
			{Name: "line\n\"quoted\" \\", Status: "succeeded", FinishedAt: at, Duration: 2 * time.Second},
			{Name: "cached", Status: "succeeded", FinishedAt: at, Duration: time.Second, Reuse: &ReuseReport{Disposition: "reused"}},
			{Name: "fresh", Status: "succeeded", FinishedAt: at, Duration: 3 * time.Second, Reuse: &ReuseReport{Disposition: "bypassed", Reason: "fresh"}},
			{Name: "never ran", Status: "skipped", FinishedAt: at, Duration: time.Second},
			{Name: "unmeasured", Status: "failed"},
		},
	})
	run := `profile="full",repository="dva",repository_id="aaaaaaaaaaaa",host="mac",`
	want := []string{
		`dva_ci_run_duration_seconds{` + run + `status="failed"} 61.5 1800000000123`,
		`dva_ci_run_resource_wait_seconds{` + run + `status="failed"} 1.5 1800000000123`,
		`dva_ci_run_execution_seconds{` + run + `status="failed"} 60 1800000000123`,
		`dva_ci_step_duration_seconds{` + run + `step="line\n\"quoted\" \\",status="succeeded",reuse="executed"} 2 1800000000123`,
		`dva_ci_step_duration_seconds{` + run + `step="cached",status="succeeded",reuse="reused"} 1 1800000000123`,
		`dva_ci_step_duration_seconds{` + run + `step="fresh",status="succeeded",reuse="executed"} 3 1800000000123`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("samples:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestMetricSamplesOmitExecutionOfARunThatOnlyWaited(t *testing.T) {
	t.Parallel()
	wait := "15m0s"
	got := strings.Join(metricSamples(Report{
		Profile: "full", Status: "timed_out", FinishedAt: time.Unix(1_800_000_000, 0), Duration: 15 * time.Minute,
		Admission: &AdmissionObservation{WaitDuration: &wait},
	}), "\n")
	if !strings.Contains(got, "dva_ci_run_resource_wait_seconds") || strings.Contains(got, "dva_ci_run_execution_seconds") {
		t.Errorf("samples:\n%s", got)
	}
}
