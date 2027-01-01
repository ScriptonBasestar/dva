package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

const testRunStart = "2027-01-01T10:00:00Z"

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// fakeGitHub answers the run list and the job list with fixed JSON, so observe
// runs unchanged and never reaches the network.
func fakeGitHub(t *testing.T, runs, jobs string) {
	t.Helper()
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = roundTrip(func(req *http.Request) (*http.Response, error) {
		body := ""
		switch req.URL.Path {
		case "/repos/o/r/actions/workflows/ci.yml/runs":
			body = runs
		case "/repos/o/r/actions/runs/7/jobs":
			body = jobs
		default:
			return nil, fmt.Errorf("unexpected request %s", req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Status: "200 OK", Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
}

func testCandidate() *candidate {
	return &candidate{
		args:   arguments{sourceSHA: testSource},
		policy: policy{GitHubRepository: "o/r", Workflow: ".github/workflows/ci.yml", Event: "push", RequiredJobs: []string{"lint", "test"}},
	}
}

func runJSON(attempt int) string {
	return fmt.Sprintf(`{"total_count":1,"workflow_runs":[{"id":7,"run_attempt":%d,"event":"push","status":"completed","conclusion":"success",
		"head_sha":%q,"path":".github/workflows/ci.yml","created_at":"2027-01-01T09:00:00Z","run_started_at":%q,
		"repository":{"full_name":"o/r"},"head_repository":{"full_name":"o/r"}}]}`, attempt, testSource, testRunStart)
}

func jobJSON(id, attempt int, name, started string) string {
	return fmt.Sprintf(`{"id":%d,"run_id":7,"run_attempt":%d,"name":%q,"head_sha":%q,"status":"completed","conclusion":"success",
		"started_at":%q,"completed_at":"2027-01-01T10:05:00Z"}`, id, attempt, name, testSource, started)
}

func jobsJSON(jobs ...string) string {
	return fmt.Sprintf(`{"total_count":%d,"jobs":[%s]}`, len(jobs), strings.Join(jobs, ","))
}

func TestObserveAcceptsCompleteAttempts(t *testing.T) {
	for _, attempt := range []int{1, 2} {
		t.Run(fmt.Sprintf("attempt %d", attempt), func(t *testing.T) {
			// A job may start in the same second as its run.
			fakeGitHub(t, runJSON(attempt), jobsJSON(
				jobJSON(12, attempt, "test", "2027-01-01T10:00:05Z"),
				jobJSON(11, attempt, "lint", testRunStart),
			))
			o, err := observe(t.Context(), testCandidate())
			if err != nil {
				t.Fatal(err)
			}
			if o.run.RunAttempt != attempt || len(o.jobs) != 2 || o.jobs[0].Name != "lint" || o.jobs[1].Name != "test" {
				t.Fatalf("observation = %+v", o)
			}
		})
	}
}

func TestObserveRefusesPartialRerun(t *testing.T) {
	// GitHub gives the job that did not run again the new attempt number and
	// keeps its first start time.
	fakeGitHub(t, runJSON(2), jobsJSON(
		jobJSON(21, 2, "lint", "2027-01-01T09:00:05Z"),
		jobJSON(22, 2, "test", "2027-01-01T10:00:05Z"),
	))
	_, err := observe(t.Context(), testCandidate())
	requireError(t, err, `job "lint" was carried over`, "re-run all jobs")
}

func TestObserveRefusesJobOfAnotherAttempt(t *testing.T) {
	fakeGitHub(t, runJSON(2), jobsJSON(
		jobJSON(11, 1, "lint", "2027-01-01T10:00:05Z"),
		jobJSON(22, 2, "test", "2027-01-01T10:00:05Z"),
	))
	_, err := observe(t.Context(), testCandidate())
	requireError(t, err, `job "lint" does not belong to attempt 2`)
}

func TestObserveNamesTheCauseWhenThereIsNoRun(t *testing.T) {
	fakeGitHub(t, `{"total_count":0,"workflow_runs":[]}`, "")
	_, err := observe(t.Context(), testCandidate())
	requireError(t, err, "GitHub has no push run", "on.push.branches", "ci/full/**", testSource)
}

func requireError(t *testing.T, err error, parts ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("observe accepted the run, want a refusal")
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not contain %q", err, part)
		}
	}
}
