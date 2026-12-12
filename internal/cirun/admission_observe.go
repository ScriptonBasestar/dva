package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

type AdmissionObservation struct {
	Class             string  `json:"class"`
	Priority          string  `json:"priority"`
	PolicyFingerprint string  `json:"policy_fingerprint,omitempty"`
	Outcome           string  `json:"outcome"`
	WaitDuration      *string `json:"wait_duration"`
	ExecutionDuration *string `json:"execution_duration"`
	ClaimID           string  `json:"claim_id,omitempty"`
}

func admissionWait(ctx context.Context, dir string, p resourceadmission.Policy, digest, class, priority string, share resourceadmission.Share, label string, out io.Writer) (*resourceadmission.Lease, *AdmissionObservation, error) {
	obs := &AdmissionObservation{Class: class, Priority: priority, PolicyFingerprint: digest, Outcome: "waiting"}
	start := time.Now()
	_, _ = fmt.Fprintf(out, "ci admission %s waiting class=%s priority=%s\n", label, class, priority)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				_, _ = fmt.Fprintf(out, "ci admission %s waiting elapsed=%s\n", label, time.Since(start).Round(time.Second))
				logAdmissionSnapshot(dir, digest, label, out)
			}
		}
	}()
	lease, err := resourceadmission.AcquireShare(ctx, dir, p, digest, class, priority, share)
	close(stop)
	<-done
	duration := time.Since(start).String()
	obs.WaitDuration = &duration
	if err != nil {
		var blocked *resourceadmission.QuarantineBlockedError
		switch {
		case errors.As(err, &blocked):
			obs.Outcome = "quarantine_blocked"
		case errors.Is(err, context.DeadlineExceeded):
			obs.Outcome = "timed_out"
		case errors.Is(err, context.Canceled):
			obs.Outcome = "canceled"
		default:
			obs.Outcome = "failed"
		}
		_, _ = fmt.Fprintf(out, "ci admission %s %s waited=%s\n", label, obs.Outcome, duration)
		logAdmissionSnapshot(dir, digest, label, out)
		return nil, obs, err
	}
	obs.Outcome = "acquired"
	obs.ClaimID = lease.ID()
	_, _ = fmt.Fprintf(out, "ci admission %s acquired waited=%s\n", label, duration)
	return lease, obs, nil
}

// A diagnostic snapshot has its own short deadline because the admission
// context may already be canceled. It never changes or grants admission.
func logAdmissionSnapshot(dir, digest, label string, out io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	entries, err := resourceadmission.Status(ctx, dir, digest)
	if err != nil {
		_, _ = fmt.Fprintf(out, "ci admission %s snapshot=unavailable\n", label)
		return
	}
	snapshot := resourceadmission.SummarizeWaitStatus(entries)
	_, _ = fmt.Fprintf(out, "ci admission %s snapshot running_heavy=%d running_light=%d waiting=%d quarantined=%d other=%d\n",
		label, snapshot.RunningHeavy, snapshot.RunningLight, snapshot.Waiting, snapshot.Quarantined, snapshot.Other)
}
