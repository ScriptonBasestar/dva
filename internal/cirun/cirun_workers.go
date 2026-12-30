package cirun

import (
	"runtime"
	"strconv"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// StepWorkers exposes the same bounded worker evidence as a step receipt.
type StepWorkers struct {
	Step         string        `json:"step"`
	WorkerBudget *WorkerBudget `json:"worker_budget,omitempty"`
}

func availableCPUs() int { return runtime.NumCPU() }

func toolWorkerBudget(p config.CIProfile, cpu int) (int, string) {
	if p.ToolJobs != nil {
		return *p.ToolJobs, "profile.tool_jobs"
	}
	s := max(1, min(max(1, p.MaxParallel), len(p.Steps)))
	return max(1, min(4, max(1, cpu))/s), "computed(cpu/max_parallel)"
}

func workerBudget(env []string, step map[string]string, inherited []string, jobs int, source string) *WorkerBudget {
	values := map[string]int{}
	for _, key := range []string{"DVA_CI_JOBS", "CARGO_BUILD_JOBS", "RUST_TEST_THREADS"} {
		value, err := strconv.Atoi(environmentValue(env, key))
		if err != nil || value < 1 {
			return nil
		}
		values[key] = value
	}
	origin := func(key, fallback string) string {
		if limit, err := strconv.Atoi(environmentValue(inherited, "DVA_RESOURCE_WORKER_LIMIT")); err == nil && limit > 0 {
			original := environmentValue(inherited, key)
			if value, ok := step[key]; ok {
				original = value
			}
			if before, err := strconv.Atoi(original); err == nil && before > limit && environmentValue(env, key) == strconv.Itoa(limit) {
				return "admission"
			}
		}
		if _, ok := step[key]; ok {
			return "step.environment"
		}
		if environmentValue(inherited, key) != "" {
			return "inherited.environment"
		}
		return fallback
	}
	observed := func(value, source string) *ObservedWorker {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return nil
		}
		return &ObservedWorker{Value: n, Source: source}
	}
	rawFlags := environmentValue(env, "GOFLAGS")
	original := environmentValue(inherited, "GOFLAGS")
	goSource := "inherited.environment"
	if value, ok := step["GOFLAGS"]; ok {
		original = value
		goSource = "step.environment"
	}
	_, requested := resourceadmission.GoFlags(original, 0)
	_, applied := resourceadmission.GoFlags(rawFlags, 0)
	if requested == 0 && goSource != "step.environment" {
		goSource = "default"
	}
	limit, _ := strconv.Atoi(environmentValue(inherited, "DVA_RESOURCE_WORKER_LIMIT"))
	check := ""
	if limit > 0 {
		procs, _ := strconv.Atoi(environmentValue(env, "GOMAXPROCS"))
		switch {
		case applied > limit || procs > limit:
			check = "exceeds_limit"
		case applied < 1 || procs < 1:
			check = "unknown"
		case requested > limit && applied == limit:
			check = "capped"
			goSource = "admission"
		case requested > 0 && requested != applied:
			check = "mismatch"
		default:
			check = "within_limit"
		}
	} else {
		limit = 0
		requested = 0
	}
	goJobs := observed(strconv.Itoa(applied), goSource)
	return &WorkerBudget{
		AdmissionLimit: limit, RequestedGoJobs: requested, GoCheck: check,
		GoMaxProcs:             observed(environmentValue(env, "GOMAXPROCS"), origin("GOMAXPROCS", "default")),
		GoPackageJobs:          goJobs,
		PytestWorkers:          observed(environmentValue(env, "PYTEST_WORKERS"), origin("PYTEST_WORKERS", "unknown")),
		PytestXdistAutoWorkers: observed(environmentValue(env, "PYTEST_XDIST_AUTO_NUM_WORKERS"), origin("PYTEST_XDIST_AUTO_NUM_WORKERS", "unknown")),
		PytestMaxWorkers:       observed(environmentValue(env, "PYTEST_MAX_WORKERS"), origin("PYTEST_MAX_WORKERS", "unknown")),
		ToolJobs:               jobs,
		Source:                 source,
		DVAJobs:                values["DVA_CI_JOBS"],
		CargoBuildJobs:         values["CARGO_BUILD_JOBS"],
		CargoBuildJobsSource:   origin("CARGO_BUILD_JOBS", source),
		RustTestThreads:        values["RUST_TEST_THREADS"],
		RustTestThreadsSource:  origin("RUST_TEST_THREADS", "default"),
	}
}

// WorkerPlan uses the same owning environment and worker resolver as execution.
func WorkerPlan(p config.CIProfile, inherited []string) []StepWorkers {
	jobs, source := toolWorkerBudget(p, availableCPUs())
	return workerPlan(p, inherited, jobs, source)
}

func workerPlan(p config.CIProfile, inherited []string, jobs int, source string) []StepWorkers {
	result := make([]StepWorkers, 0, len(p.Steps))
	for _, step := range p.Steps {
		if step.OCI != nil {
			result = append(result, StepWorkers{Step: step.Name})
			continue
		}
		env := ciEnv(inherited, step.Environment, jobs)
		result = append(result, StepWorkers{Step: step.Name, WorkerBudget: workerBudget(env, step.Environment, inherited, jobs, source)})
	}
	return result
}
