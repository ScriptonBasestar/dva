package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"time"
)

const (
	githubAPI      = "https://api.github.com"
	githubPageSize = 100
	githubMaxBody  = 8 << 20
)

type githubRepo struct {
	FullName string `json:"full_name"`
}

type workflowRun struct {
	ID             int64      `json:"id"`
	RunAttempt     int        `json:"run_attempt"`
	Event          string     `json:"event"`
	Status         string     `json:"status"`
	Conclusion     *string    `json:"conclusion"`
	HeadSHA        string     `json:"head_sha"`
	Path           string     `json:"path"`
	CreatedAt      time.Time  `json:"created_at"`
	RunStartedAt   time.Time  `json:"run_started_at"`
	Repository     githubRepo `json:"repository"`
	HeadRepository githubRepo `json:"head_repository"`
}

type workflowJob struct {
	ID          int64      `json:"id"`
	RunID       int64      `json:"run_id"`
	RunAttempt  int        `json:"run_attempt"`
	Name        string     `json:"name"`
	HeadSHA     string     `json:"head_sha"`
	Status      string     `json:"status"`
	Conclusion  *string    `json:"conclusion"`
	StartedAt   *time.Time `json:"started_at"`
	CompletedAt *time.Time `json:"completed_at"`
}

// observation is one successful CI run of S and the jobs of its latest attempt.
type observation struct {
	run  workflowRun
	jobs []workflowJob
}

// observe asks GitHub, without trusting anything stored locally, for the
// latest run of the policy workflow on S and requires it and every job of its
// latest attempt to have succeeded. It refuses an attempt that re-ran only some
// of the jobs.
func observe(ctx context.Context, c *candidate) (*observation, error) {
	p := c.policy
	query := url.Values{"head_sha": {c.args.sourceSHA}, "event": {p.Event}, "per_page": {strconv.Itoa(githubPageSize)}}
	var runs struct {
		TotalCount   int           `json:"total_count"`
		WorkflowRuns []workflowRun `json:"workflow_runs"`
	}
	runsURL := fmt.Sprintf("%s/repos/%s/actions/workflows/%s/runs?%s", githubAPI, p.GitHubRepository, url.PathEscape(path.Base(p.Workflow)), query.Encode())
	if err := githubGet(ctx, runsURL, &runs); err != nil {
		return nil, err
	}
	if runs.TotalCount > githubPageSize || len(runs.WorkflowRuns) != runs.TotalCount {
		return nil, fmt.Errorf("GitHub listed %d runs for %s; expected one complete page", runs.TotalCount, c.args.sourceSHA)
	}
	var matching []workflowRun
	for _, run := range runs.WorkflowRuns {
		if run.HeadSHA == c.args.sourceSHA && run.Event == p.Event && run.Path == p.Workflow &&
			run.Repository.FullName == p.GitHubRepository && run.HeadRepository.FullName == p.GitHubRepository {
			matching = append(matching, run)
		}
	}
	if len(matching) == 0 {
		return nil, fmt.Errorf("GitHub has no %s run of %s for %s: either the run has not started yet, or the commit was pushed only to branches outside the workflow's on.push.branches (a dev/** push does not start it); push this commit to a ci/full/** branch and wait for CI, or integrate by review", p.Event, p.Workflow, c.args.sourceSHA)
	}
	latest := slices.MaxFunc(matching, func(a, b workflowRun) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
	})
	if latest.Status != "completed" || latest.Conclusion == nil || *latest.Conclusion != "success" {
		return nil, fmt.Errorf("latest CI run %d for %s is %s/%s, not completed/success", latest.ID, c.args.sourceSHA, latest.Status, deref(latest.Conclusion))
	}
	if latest.RunAttempt < 1 || latest.RunStartedAt.IsZero() {
		return nil, fmt.Errorf("CI run %d has no attempt or start time", latest.ID)
	}
	var jobs struct {
		TotalCount int           `json:"total_count"`
		Jobs       []workflowJob `json:"jobs"`
	}
	jobsURL := fmt.Sprintf("%s/repos/%s/actions/runs/%d/jobs?filter=latest&per_page=%d", githubAPI, p.GitHubRepository, latest.ID, githubPageSize)
	if err := githubGet(ctx, jobsURL, &jobs); err != nil {
		return nil, err
	}
	if jobs.TotalCount == 0 || jobs.TotalCount > githubPageSize || len(jobs.Jobs) != jobs.TotalCount {
		return nil, fmt.Errorf("GitHub listed %d jobs for run %d; expected one complete, non-empty page", jobs.TotalCount, latest.ID)
	}
	seen := map[string]bool{}
	for _, job := range jobs.Jobs {
		if job.Name == "" || seen[job.Name] {
			return nil, fmt.Errorf("run %d has an empty or duplicate job name %q", latest.ID, job.Name)
		}
		seen[job.Name] = true
		if job.RunID != latest.ID || job.RunAttempt != latest.RunAttempt || job.HeadSHA != c.args.sourceSHA {
			return nil, fmt.Errorf("job %q does not belong to attempt %d of run %d for %s", job.Name, latest.RunAttempt, latest.ID, c.args.sourceSHA)
		}
		if job.Status != "completed" || job.Conclusion == nil || *job.Conclusion != "success" {
			return nil, fmt.Errorf("job %q of run %d is %s/%s, not completed/success", job.Name, latest.ID, job.Status, deref(job.Conclusion))
		}
		if job.StartedAt == nil || job.CompletedAt == nil || job.CompletedAt.Before(*job.StartedAt) {
			return nil, fmt.Errorf("job %q of run %d has no valid start and completion time", job.Name, latest.ID)
		}
		// After "re-run failed jobs" GitHub lists each job that did not run
		// again under the new attempt number with a new ID, but keeps its
		// original start time. Only that time shows the job was carried over.
		if latest.RunAttempt > 1 && job.StartedAt.Before(latest.RunStartedAt) {
			return nil, fmt.Errorf("job %q was carried over from an earlier attempt: attempt %d of run %d re-ran only some jobs; re-run all jobs, then record the evidence again", job.Name, latest.RunAttempt, latest.ID)
		}
	}
	for _, name := range p.RequiredJobs {
		if !seen[name] {
			return nil, fmt.Errorf("run %d has no required job %q", latest.ID, name)
		}
	}
	slices.SortFunc(jobs.Jobs, func(a, b workflowJob) int { return cmp.Compare(a.Name, b.Name) })
	return &observation{run: latest, jobs: jobs.Jobs}, nil
}

func deref(value *string) string {
	if value == nil {
		return "null"
	}
	return *value
}

// githubGet reads one JSON document. A token from GH_TOKEN or GITHUB_TOKEN is
// sent when present (rate limit); the public repository needs none.
func githubGet(ctx context.Context, target string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "dva-cievidence")
	if token := cmp.Or(os.Getenv("GH_TOKEN"), os.Getenv("GITHUB_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("GitHub API request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, githubMaxBody+1))
	if err != nil {
		return fmt.Errorf("GitHub API read failed: %w", err)
	}
	if len(body) > githubMaxBody {
		return fmt.Errorf("GitHub API response exceeds %d bytes", githubMaxBody)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub API %s answered %s (rate limit remaining %q)", req.URL.Path, resp.Status, resp.Header.Get("X-RateLimit-Remaining"))
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("GitHub API %s returned malformed JSON: %w", req.URL.Path, err)
	}
	return nil
}
