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

func TestDirectExecutionProofRequiresCompleteEvidence(t *testing.T) {
	now := time.Now()
	clean := false
	duration := "1s"
	for _, tc := range []struct {
		name   string
		change func(*Report)
	}{
		{"no started step", func(r *Report) { r.Steps = nil }},
		{"dispatch only", func(r *Report) { r.Steps[0].OSWaitResources = nil }},
		{"failed launch", func(r *Report) { r.Steps[0].LaunchFailed = true }},
		{"failed step", func(r *Report) { r.Steps = append(r.Steps, StepReport{Status: "failed"}) }},
		{"canceled step", func(r *Report) { r.Steps[0].Status = "canceled" }},
		{"changed head", func(r *Report) { r.RequestedHead = "other" }},
		{"dirty", func(r *Report) { r.Attestation.Dirty = nil }},
		{"changed input", func(r *Report) { r.Attestation.After = "other" }},
		{"external", func(r *Report) { r.ExternalDeadline = &ExternalDeadline{Binding: true} }},
		{"uncertain", func(r *Report) { r.CleanupUncertain = true }},
		{"unreleased", func(r *Report) { r.Admission.Outcome = "quarantined" }},
		{"joined", func(r *Report) { r.Queue.Role = "joined" }},
		{"scheduled", func(r *Report) { r.Provenance.Trigger = "scheduled" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Report{ID: "id", Profile: "dev", Status: "timed_out", FinishedAt: now, RequestedHead: "head",
				Queue: &QueueObservation{Role: "leader"}, Provenance: &ReceiptProvenance{Trigger: "direct"},
				Admission:   &AdmissionObservation{Outcome: "completed", ClaimID: "claim", ExecutionDuration: &duration},
				Attestation: Attestation{Available: true, Before: "same", After: "same", Commit: "head", Dirty: &clean},
				Steps:       []StepReport{{Status: "timed_out", StartedAt: now, FinishedAt: now, OSWaitResources: &OSWaitResources{}}},
			}
			var out strings.Builder
			proof := &executionExpiry{context.DeadlineExceeded}
			ReportCheckFailure(&out, r, proof)
			if out.String() != "dev-execution-timeout-v1\n" {
				t.Fatalf("baseline signal %q", out.String())
			}
			out.Reset()
			tc.change(&r)
			ReportCheckFailure(&out, r, proof)
			if out.Len() != 0 {
				t.Fatalf("unexpected signal %q", out.String())
			}
		})
	}
}
