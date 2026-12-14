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
	a := r.Attestation
	if r.Profile != "dev" || r.Status != "failed" || r.ID == "" || r.FinishedAt.IsZero() || r.CleanupUncertain || r.Queue == nil || r.Queue.Role != "leader" ||
		!a.Available || a.Commit == "" || a.Dirty == nil || *a.Dirty || a.Before == "" || a.Before != a.After {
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
