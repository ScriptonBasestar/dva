package cirun

import (
	"context"
	"errors"
	"io"
)

var errCIStepFailed = errors.New("ci step failed")

// checkExit originates only at the native step's Wait, never a Git probe.
type checkExit struct{ error }

func (e checkExit) Unwrap() error { return e.error }

// Count only normal step exits. Cancellation of the internal fail-fast
// context is expected; any other error leaf invalidates the observation.
func checkExits(err error) (int, bool) {
	switch e := err.(type) {
	case checkExit:
		return 1, true
	case interface{ Unwrap() []error }:
		total := 0
		for _, child := range e.Unwrap() {
			n, ok := checkExits(child)
			if !ok {
				return 0, false
			}
			total += n
		}
		return total, true
	case interface{ Unwrap() error }:
		return checkExits(e.Unwrap())
	default:
		return 0, err == context.Canceled || err == errCIStepFailed
	}
}

// ReportCheckFailure never changes the CI verdict. Missing or incomplete
// evidence leaves the supervisor's retry disabled.
func ReportCheckFailure(w io.Writer, r Report, err error) {
	if proof, ok := err.(*admissionExpiry); ok {
		if r.Profile == "dev" && r.Status == "timed_out" && r.Queue != nil && r.Queue.Role == "leader" &&
			r.ID != "" && !r.FinishedAt.IsZero() && len(r.Steps) == 0 && !r.CleanupUncertain &&
			r.Admission != nil && r.Admission.ClaimID == "" &&
			r.Admission.ExecutionDuration == nil && r.Provenance != nil && r.Provenance.Trigger == "direct" &&
			r.Request == nil && r.SharedRun == "" {
			binding := r.ExternalDeadline != nil && r.ExternalDeadline.Binding
			switch {
			case proof.external && binding && r.ExternalDeadline.Source == "DVA_DEADLINE" && r.Admission.Outcome == "timed_out":
				_, _ = io.WriteString(w, "dev-admission-deadline-v1\n")
			case !proof.external && !binding && r.Admission.Outcome == "wait_timeout":
				_, _ = io.WriteString(w, "dev-admission-timeout-v1\n")
			}
		}
		return
	}
	a := r.Attestation
	if r.Profile != "dev" || r.ID == "" || r.FinishedAt.IsZero() || r.CleanupUncertain || r.Queue == nil || r.Queue.Role != "leader" ||
		!a.Available || a.Commit == "" || a.Dirty == nil || *a.Dirty || a.Before == "" || a.Before != a.After {
		return
	}
	if _, ok := err.(*executionExpiry); ok {
		if r.Status == "timed_out" && r.Provenance != nil && r.Provenance.Trigger == "direct" &&
			r.Request == nil && r.SharedRun == "" && r.Parent == nil && r.RequestedHead == a.Commit &&
			r.Admission != nil && r.Admission.Outcome == "completed" && r.Admission.ClaimID != "" &&
			r.Admission.ExecutionDuration != nil && (r.ExternalDeadline == nil || !r.ExternalDeadline.Binding) &&
			interruptedSteps(r.Steps) {
			_, _ = io.WriteString(w, "dev-execution-timeout-v1\n")
		}
		return
	}
	if r.Status != "failed" {
		return
	}
	n, ok := checkExits(err)
	if !ok || n == 0 {
		return
	}
	for _, s := range r.Steps {
		switch s.Status {
		case "failed":
			if s.LaunchFailed || s.FinishedAt.IsZero() {
				return
			}
			n--
		case "succeeded", "skipped":
		default:
			return
		}
	}
	if n == 0 {
		_, _ = io.WriteString(w, "dev-check-failed-v1\n")
	}
}

func interruptedSteps(steps []StepReport) bool {
	interrupted := false
	for _, s := range steps {
		switch s.Status {
		case "timed_out":
			if s.LaunchFailed || s.StartedAt.IsZero() || s.FinishedAt.IsZero() || s.OSWaitResources == nil {
				return false
			}
			interrupted = true
		case "succeeded", "skipped":
		default:
			return false
		}
	}
	return interrupted
}
