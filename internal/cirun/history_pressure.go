package cirun

import (
	"math"
	"runtime"
	"time"
)

// ExecutionHost is observational. Do not consult the admission policy or mutate
// its swap-growth baseline when capturing a receipt.
type ExecutionHost struct {
	At          time.Time `json:"at"`
	LogicalCPUs int       `json:"logical_cpus"`
	Load5       *float64  `json:"load_5m,omitempty"`
	Memory      string    `json:"memory_pressure,omitempty"`
}

func captureExecutionHost() *ExecutionHost {
	s := &ExecutionHost{At: time.Now(), LogicalCPUs: runtime.NumCPU()}
	if load, _, err := readHostLoad(); err == nil && load >= 0 && !math.IsInf(load, 0) {
		s.Load5 = &load
	}
	if level, err := readMemoryPressure(); err == nil {
		switch level {
		case 0:
			s.Memory = "normal"
		case 1:
			s.Memory = "warning"
		case 2:
			s.Memory = "critical"
		}
	}
	if s.Load5 == nil && s.Memory == "" {
		return nil
	}
	return s
}

// TimeoutCounts reports observations, not causes. Parallel steps can expire
// together and a step timeout can be recorded under a failed parent run.
type TimeoutCounts struct {
	ProfileAdmission int            `json:"profile_admission"`
	StepAdmission    map[string]int `json:"step_admission"`
	Steps            map[string]int `json:"steps"`
	UnattributedRuns int            `json:"unattributed_runs"`
}

func (t *TimeoutCounts) add(r Report) {
	attributed := r.Admission != nil && r.Admission.Outcome == "timed_out"
	if attributed {
		t.ProfileAdmission++
	}
	for _, step := range r.Steps {
		switch {
		case step.Admission != nil && step.Admission.Outcome == "timed_out":
			t.StepAdmission[step.Name]++
		case step.Status == "timed_out":
			t.Steps[step.Name]++
		default:
			continue
		}
		attributed = true
	}
	if !attributed && r.Status == "timed_out" {
		t.UnattributedRuns++
	}
}
