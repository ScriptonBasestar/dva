package cirun

import (
	"sort"
	"time"
)

// HistoryAnalysis reports individual receipts without asserting that unknown
// host, configuration, or cache conditions make them comparable.
type HistoryAnalysis struct {
	Root          string               `json:"root"`
	Profile       string               `json:"profile"`
	Comparability string               `json:"comparability"`
	StatusCounts  map[string]int       `json:"status_counts"`
	Runs          []HistoryRun         `json:"runs"`
	Observations  []HistoryObservation `json:"observations"`
}

type HistoryRun struct {
	ID                      string        `json:"id"`
	Status                  string        `json:"status"`
	StartedAt               time.Time     `json:"started_at"`
	Duration                *string       `json:"duration"`
	LogPath                 string        `json:"log_path"`
	Steps                   []HistoryStep `json:"steps"`
	Slowest                 []HistoryStep `json:"slowest_steps"`
	RecordedDurationRanking []HistoryStep `json:"recorded_duration_ranking"`
}

// VerificationCounts preserves the terminal outcome. A single run can have
// both an unverified step and a different failed step.
type VerificationCounts struct {
	UnverifiedRuns   int `json:"unverified_runs"`
	UnverifiedSteps  int `json:"unverified_steps"`
	OtherFailedSteps int `json:"other_failed_steps"`
}

func (s StepReport) recordedUnverifiedCode() int {
	if s.Status == "failed" && !s.LaunchFailed && s.OCI == nil && s.UnverifiedExitCode > 0 && s.UnverifiedExitCode < 124 {
		return s.UnverifiedExitCode
	}
	return 0
}

func (v *VerificationCounts) add(r Report) {
	before := v.UnverifiedSteps
	for _, s := range r.Steps {
		if s.recordedUnverifiedCode() != 0 {
			v.UnverifiedSteps++
		} else if s.Status == "failed" || s.Status == "timed_out" {
			v.OtherFailedSteps++
		}
	}
	if v.UnverifiedSteps > before {
		v.UnverifiedRuns++
	}
}

func (r Report) Verification() VerificationCounts {
	var v VerificationCounts
	v.add(r)
	return v
}

type HistoryStep struct {
	UnverifiedExitCode int     `json:"unverified_exit_code,omitempty"`
	Name               string  `json:"name"`
	Status             string  `json:"status"`
	Duration           *string `json:"duration"`
	ReuseDisposition   string  `json:"reuse_disposition"`
	OriginalRunID      string  `json:"original_run_id,omitempty"`
}

// AnalyzeHistory selects the exact recorded root and profile; an absent host,
// cache or configuration identity must never be treated as a common cohort.
func AnalyzeHistory(reports []Report, root, profile string) HistoryAnalysis {
	a := HistoryAnalysis{Root: root, Profile: profile, Comparability: "unknown: complete host, configuration and cache comparability is not established", StatusCounts: map[string]int{}, Runs: []HistoryRun{}, Observations: []HistoryObservation{}}
	remaining := maxHistoryStepObservations
	for _, r := range reports {
		if r.Root != root || r.Profile != profile {
			continue
		}
		a.StatusCounts[r.Status]++
		a.Observations = append(a.Observations, projectHistoryObservation(r, &remaining))
		a.Runs = append(a.Runs, projectHistoryRun(r))
	}
	return a
}

func projectHistoryRun(r Report) HistoryRun {
	run := HistoryRun{ID: r.ID, Status: r.Status, StartedAt: r.StartedAt, LogPath: r.LogPath, Steps: []HistoryStep{}, Slowest: []HistoryStep{}, RecordedDurationRanking: []HistoryStep{}}
	if !r.FinishedAt.IsZero() {
		d := r.Duration.String()
		run.Duration = &d
	}
	var completed []StepReport
	var recorded []struct {
		step     HistoryStep
		duration time.Duration
	}
	for _, s := range r.Steps {
		step := HistoryStep{Name: s.Name, Status: s.Status, UnverifiedExitCode: s.recordedUnverifiedCode(), ReuseDisposition: "unknown"}
		if s.Reuse != nil {
			step.ReuseDisposition = s.Reuse.Disposition
			step.OriginalRunID = s.Reuse.OriginalRunID
			if step.ReuseDisposition == "" {
				step.ReuseDisposition = "unknown"
			}
		}
		if !s.FinishedAt.IsZero() && (s.Status == "succeeded" || s.Status == "failed" || s.Status == "timed_out" || s.Status == "canceled") {
			d := s.Duration.String()
			step.Duration = &d
			recorded = append(recorded, struct {
				step     HistoryStep
				duration time.Duration
			}{step, s.Duration})
			if step.ReuseDisposition == "executed" || step.ReuseDisposition == "bypassed" {
				completed = append(completed, s)
			}
		}
		run.Steps = append(run.Steps, step)
	}
	sort.SliceStable(recorded, func(i, j int) bool { return recorded[i].duration > recorded[j].duration })
	for i, item := range recorded {
		if i == 5 {
			break
		}
		run.RecordedDurationRanking = append(run.RecordedDurationRanking, item.step)
	}
	sort.SliceStable(completed, func(i, j int) bool { return completed[i].Duration > completed[j].Duration })
	for i, s := range completed {
		if i == 5 {
			break
		}
		d := s.Duration.String()
		run.Slowest = append(run.Slowest, HistoryStep{Name: s.Name, Status: s.Status, UnverifiedExitCode: s.recordedUnverifiedCode(), Duration: &d, ReuseDisposition: s.Reuse.Disposition, OriginalRunID: s.Reuse.OriginalRunID})
	}
	return run
}
