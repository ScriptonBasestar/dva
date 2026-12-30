package cirun

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

type retryStepsKey struct{}

// A pre-execution admission rollback clears Reason, not the counted
// attempt, its receipt or the timestamp of the retry decision.
func interruptedAttempt(r QueueRequestRecord) bool {
	if r.Attempts < 1 || r.Receipt == "" || r.RetryQueuedAt.IsZero() {
		return false
	}
	for _, a := range r.DrainAttempts {
		if a.At.Equal(r.RetryQueuedAt) && (a.Reason == "canceled" || a.Reason == "timed_out" || a.Reason == ReasonWindowBoundary) {
			return true
		}
	}
	return false
}

// Bind only attempts of the same local request. Hash the resolved environment
// before adding the per-attempt run ID, log and event paths.
func retryKey(rec QueueRequestRecord, opts Options, profile string) string {
	p := opts.Profile
	if opts.Fresh || p.Fresh || p.Purpose == "release" || len(p.QueueJUnit) > 0 || len(p.ExternalGitInputs) > 0 || p.QueuePrepare != nil || rec.Key == "" || profile == "" {
		return ""
	}
	engine, err := reuseEngineHash()
	if err != nil {
		return ""
	}
	shell, err := hashPath("/bin/sh")
	if err != nil {
		return ""
	}
	data, err := json.Marshal([]any{rec.ID, rec.Key, profile, engine, shell, opts.Root, environmentMap(opts.Env), opts.HeldLease.Class, opts.HeldLease.Cores, opts.HeldLease.WorkerCap, opts.HeldLease.Policy.WorkerLimit(opts.HeldLease.Class, "background", opts.HeldLease.Cores)})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func cleanRetryInput(r Report) bool {
	a := r.Attestation
	return !r.Fresh && r.Request != nil && r.Request.RetryKey != "" && r.Provenance != nil &&
		r.Provenance.Trigger == "queue_drain" && r.Provenance.ProfileSHA256 != "" &&
		a.Available && a.Before != "" && a.Dirty != nil && !*a.Dirty && a.Commit != "" && a.Commit == r.Request.Head
}

// Rerun producers and conditional work. A clean checkout cannot be assumed
// to contain prior generated files, even with a warm compiler cache.
func resumeSteps(prev *Report, now Report, p config.CIProfile) map[string]ReuseReport {
	if prev == nil || !cleanRetryInput(*prev) || !cleanRetryInput(now) ||
		(prev.Status != "canceled" && prev.Status != "timed_out") || prev.ID == "" || prev.ID == now.ID ||
		prev.Request.Attempt < 1 || prev.Request.Attempt+1 != now.Request.Attempt ||
		prev.Request.ID != now.Request.ID || prev.Request.Head != now.Request.Head || prev.Request.Base != now.Request.Base || prev.Request.Root != now.Request.Root ||
		prev.Request.RetryKey != now.Request.RetryKey || prev.Root != now.Root || prev.Profile != now.Profile ||
		prev.Subproject != now.Subproject || prev.Contract != now.Contract || prev.ContractRevision != now.ContractRevision ||
		*prev.Provenance != *now.Provenance || prev.Attestation.Before != now.Attestation.Before || prev.Attestation.After != now.Attestation.Before ||
		prev.Admission == nil || prev.Admission.Outcome != "held" || prev.FinishedAt.IsZero() ||
		prev.FinishedAt.After(now.StartedAt) || now.StartedAt.Sub(prev.FinishedAt) > 24*time.Hour || len(prev.Steps) != len(p.Steps) {
		return nil
	}
	producer := map[string]bool{}
	for _, s := range p.Steps {
		for _, dep := range s.DependsOn {
			producer[dep] = true
		}
	}
	out := map[string]ReuseReport{}
	for i, s := range p.Steps {
		old := prev.Steps[i]
		if old.Name != s.Name {
			return nil
		}
		if producer[s.Name] || s.Reuse != nil || s.Condition != nil || s.ChildCI != "" || s.OCI != nil || s.HostSlot || s.SelectionOnly ||
			old.RetryInputs == "" || old.Status != "succeeded" || old.Error != "" || old.UnverifiedExitCode != 0 || old.SkipReason != "" || old.LaunchFailed || old.Reuse != nil ||
			old.StartedAt.IsZero() || old.StartedAt.Before(prev.StartedAt) || old.FinishedAt.Before(old.StartedAt) || old.FinishedAt.After(prev.FinishedAt) {
			continue
		}
		out[s.Name] = ReuseReport{Disposition: "reused", Reason: "queue_retry", OriginalRunID: prev.ID, OriginalDuration: old.Duration, FinishedAt: old.FinishedAt, Key: old.RetryInputs}
	}
	return out
}
