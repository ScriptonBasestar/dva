package cirun

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRepairEvidence(t *testing.T) {
	now := time.Now()
	clean := false
	fail := checkExit{errors.New("exit status 1")}
	normal := errors.Join(fail, context.Canceled)
	for _, tc := range []struct {
		name  string
		err   error
		allow bool
	}{
		{"normal", normal, true}, {"continued", errors.Join(fail, errCIStepFailed), true},
		{"launch", normal, false}, {"joined", normal, false}, {"dirty", normal, false}, {"changed", normal, false},
		{"timeout", errors.Join(fail, context.DeadlineExceeded), false},
		{"cleanup", errors.Join(fail, errors.New("cleanup")), false}, {"stale", normal, false}, {"missing", nil, false},
		{"noexit", errors.New("exit status 1"), false},
	} {
		r := Report{ID: "id", Profile: "dev", Status: "failed", FinishedAt: now, Queue: &QueueObservation{Role: "leader"}, Attestation: Attestation{Available: true, Before: "same", After: "same", Commit: "head", Dirty: &clean}, Steps: []StepReport{{Status: "failed", FinishedAt: now}}}
		switch tc.name {
		case "launch":
			r.Steps[0].LaunchFailed = true
		case "joined":
			r.Queue.Role = "joined"
		case "dirty":
			r.Attestation.Dirty = nil
		case "changed":
			r.Attestation.After = "moved"
		case "stale":
			r.Status = "stale"
		}
		var b strings.Builder
		ReportCheckFailure(&b, r, tc.err)
		expected := ""
		if tc.allow {
			expected = "dev-check-failed-v1\n"
		}
		if b.String() != expected {
			t.Errorf("%s: evidence %q", tc.name, b.String())
		}
	}
}

func TestDirectWaitProofRejectsOtherDeadlinesAndMixedErrors(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(ErrDirectWait)
	for _, cause := range []error{
		errDirectTotal, context.DeadlineExceeded, errors.Join(ErrDirectWait, context.Canceled),
		errors.Join(ErrDirectWait, errors.New("cleanup")),
	} {
		w := directWait{attempts: 1}
		w.observeExpiry(ctx, cause)
		if _, ok := w.certify(errors.Join(ErrDirectWait, cause)).(*admissionExpiry); ok {
			t.Errorf("certified unrelated or mixed cause %v", cause)
		}
	}
	w := directWait{attempts: 1}
	w.observeExpiry(ctx, ErrDirectWait)
	if _, ok := w.certify(errors.Join(ErrDirectWait, context.Canceled)).(*admissionExpiry); ok {
		t.Fatal("certified cancellation after observing a deadline")
	}
}
