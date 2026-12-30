package cirun

import (
	"context"
	"os"
	"path/filepath"
)

type replayEvidence struct {
	Profile  string
	Contract string
}

// Manual replays are a separate proof. Do not reinterpret a legacy record as
// consenting to ordinary ancestor replacement or use submission diagnostics.
func replayIntent(r QueueRequestRecord) bool {
	if r.UID != os.Getuid() || r.Fresh || r.Executor != "" || r.FederationScope != "" || r.QueueSeries != "" ||
		r.QueueExpireAfter != "" || r.RequestedAt.IsZero() || r.InterruptBy != "" || !filepath.IsAbs(r.Top) ||
		!filepath.IsLocal(r.RelPath) || filepath.Join(r.Top, r.RelPath) != r.Root {
		return false
	}
	switch r.QueuePurpose {
	case "required":
		return r.QueuePolicy == "" && r.ReplacementOff == replacementOffProtected && r.SupersedeBranch == "" || r.transferableRequired()
	case "optional":
		return r.QueuePolicy == "latest-pending" && r.replacementEnabled()
	}
	return false
}

func replayProfile(ctx context.Context, r QueueRequestRecord) (replayEvidence, bool) {
	if !replayIntent(r) {
		return replayEvidence{}, false
	}
	c := queuedConfig(ctx, r)
	if c == nil {
		return replayEvidence{}, false
	}
	p, err := c.ResolveCIProfile(r.Profile)
	if err != nil || p.Purpose == "release" || p.Fresh || p.QueuePolicy == "all" || p.QueueSupersedePending != nil && !*p.QueueSupersedePending ||
		r.QueuePurpose == "required" && p.QueueRequiredPolicy == "all" || len(p.ExternalGitInputs) > 0 || p.QueueBaseRequired && r.Base == "" ||
		r.Base != "" && bindComparisonBase(p) != nil {
		return replayEvidence{}, false
	}
	digest, err := resolvedProfileDigest(Options{Profile: p})
	if err != nil || r.RequiredProfile != "" && (r.RequiredProfile != digest || r.RequiredContract != c.CI.Contract) {
		return replayEvidence{}, false
	}
	return replayEvidence{digest, c.CI.Contract}, true
}

func replayScope(a, b QueueRequestRecord) bool {
	if !replayIntent(a) || !replayIntent(b) || a.QueuePurpose != b.QueuePurpose || !a.RequestedAt.Before(b.RequestedAt) || a.Head == b.Head || !equalEnvStates(a.EnvFiles, b.EnvFiles) {
		return false
	}
	x, y := a.exactReviewScope(), b.exactReviewScope()
	// A verified integrated optional record can bridge worktrees.
	if a.QueuePurpose == "optional" && b.targetGroup() {
		x.top, y.top = "", ""
	}
	return x == y
}

func (s RequestStore) replayPending(r QueueRequestRecord, proof replayEvidence) bool {
	if r.State != RequestPending || r.LeaseClaim != "" || r.LiveJoins == nil || *r.LiveJoins != 0 || !r.FinishedAt.IsZero() || r.SupersededBy != "" {
		return false
	}
	// Only discount a single documented inconclusive attempt. Preserve the
	// receipt, count, retry timestamp and complete history in the actual record.
	if r.Attempts != 0 {
		if r.Attempts != 1 || r.FirstClaimedAt.IsZero() || r.RetryQueuedAt.Before(r.FirstClaimedAt) || (r.Reason != "timed_out" && r.Reason != "canceled") {
			return false
		}
		report, err := readResultReceipt(filepath.Join(filepath.Dir(s.Dir), "ci"), r.Receipt)
		req := report.Request
		if err != nil || report.Status != r.Reason || report.Profile != r.Profile || report.Subproject != r.Subproject || req == nil ||
			req.ID != r.ID || req.Root != r.Root || req.Head != r.Head || req.Base != r.Base || req.Attempt != r.Attempts ||
			report.Provenance == nil || report.Provenance.ProfileSHA256 != proof.Profile || report.Contract != proof.Contract {
			return false
		}
		var start, end bool
		var holds []DrainAttempt
		for _, a := range r.DrainAttempts {
			switch {
			case !start && a.At.Equal(r.FirstClaimedAt) && a.Reason == "running" && a.Worker != nil:
				start = true
			case start && !end && a.At.Equal(r.RetryQueuedAt) && a.Reason == r.Reason:
				end = true
			default:
				holds = append(holds, a)
			}
		}
		if !end {
			return false
		}
		r.DrainAttempts = holds
		r.Attempts = 0
		r.RetryQueuedAt = r.FinishedAt
		r.FirstClaimedAt = r.FinishedAt
	} else if r.Reason != "" || r.Receipt != "" {
		return false
	}
	// Use the standard scheduler-hold allowlist on an isolated copy.
	r.RequiredProfile, r.QueuePolicy = proof.Profile, "latest-pending"
	return r.replaceableHistory()
}
