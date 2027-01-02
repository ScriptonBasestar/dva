package cirun

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

type replayEvidence struct {
	Profile  string
	Contract string
}

// Manual replays are a separate proof. Do not reinterpret a legacy record as
// consenting to ordinary ancestor replacement or use submission diagnostics.
func localReplayInputs(r QueueRequestRecord) bool {
	if r.UID != os.Getuid() || r.Fresh || r.Executor != "" || r.FederationScope != "" || r.QueueSeries != "" ||
		r.QueueExpireAfter != "" || r.RequestedAt.IsZero() || r.InterruptBy != "" || !filepath.IsAbs(r.Top) ||
		!filepath.IsLocal(r.RelPath) || filepath.Join(r.Top, r.RelPath) != r.Root {
		return false
	}
	return true
}

func replayIntent(r QueueRequestRecord) bool {
	if !localReplayInputs(r) {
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
	_, proof, ok := checkedProfile(r, queuedConfig(ctx, r))
	return proof, ok
}

func checkedProfile(r QueueRequestRecord, c *config.Config) (config.CIProfile, replayEvidence, bool) {
	if !replayIntent(r) {
		return config.CIProfile{}, replayEvidence{}, false
	}
	return evidenceProfile(r, c)
}

func evidenceProfile(r QueueRequestRecord, c *config.Config) (config.CIProfile, replayEvidence, bool) {
	if c == nil {
		return config.CIProfile{}, replayEvidence{}, false
	}
	p, err := c.ResolveCIProfile(r.Profile)
	policy := r.requiredPolicyOf(p)
	cumulative := r.transferableRequired() && policy == "cumulative"
	if err != nil || p.Purpose == "release" || p.Fresh ||
		!cumulative && (p.QueuePolicy == "all" || p.QueueSupersedePending != nil && !*p.QueueSupersedePending) ||
		r.QueuePurpose == "required" && p.QueueRequiredPolicy == "all" || len(p.ExternalGitInputs) > 0 || p.QueueBaseRequired && r.Base == "" ||
		r.Base != "" && bindComparisonBase(p) != nil {
		return config.CIProfile{}, replayEvidence{}, false
	}
	digest, err := resolvedProfileDigest(Options{Profile: p})
	if err != nil || r.RequiredProfile != "" && (r.RequiredProfile != digest || r.RequiredContract != c.CI.Contract) {
		return config.CIProfile{}, replayEvidence{}, false
	}
	// The digest covers the declaration alone. Callers see the effective policy.
	p.QueueRequiredPolicy = policy
	return p, replayEvidence{digest, c.CI.Contract}, true
}

func replayScope(a, b QueueRequestRecord) bool {
	if !replayIntent(a) || !replayIntent(b) || a.QueuePurpose != b.QueuePurpose || !a.RequestedAt.Before(b.RequestedAt) || a.Head == b.Head || !equalEnvStates(a.EnvFiles, b.EnvFiles) {
		return false
	}
	x, y := a.exactReviewScope(), b.exactReviewScope()
	// A verified integrated optional record can bridge worktrees.
	if a.QueuePurpose == "optional" && b.targetGroup() {
		if a.targetGroup() && a.SupersedeBranch != b.SupersedeBranch || a.PendingTarget != "" && a.PendingTarget != b.SupersedeBranch {
			return false
		}
		x.top, y.top = "", ""
	}
	if a.QueuePurpose == "optional" && !b.targetGroup() && (a.SupersedeBranch != b.SupersedeBranch || a.PendingTarget != b.PendingTarget) {
		return false
	}
	return x == y
}

func (s RequestStore) replayPending(r QueueRequestRecord, proof replayEvidence) bool {
	return s.replayPendingWith(r, proof, false)
}

// A profile deadline can mask a failed step when fail_fast is disabled.
// Only a fully accounted timeout with no competing verdict may move ranges.
func timeoutOnly(steps []StepReport) bool {
	names := make(map[string]bool, len(steps))
	timedOut := false
	for _, step := range steps {
		if step.Name == "" || names[step.Name] || step.LaunchFailed || step.UnverifiedExitCode != 0 || step.SkipReason != "" {
			return false
		}
		names[step.Name] = true
		switch step.Status {
		case "timed_out":
			timedOut = true
		case "succeeded":
			if step.Error != "" {
				return false
			}
		default:
			return false
		}
	}
	return timedOut
}

func (s RequestStore) replayPendingWith(r QueueRequestRecord, proof replayEvidence, requireTimeoutOnly bool) bool {
	if r.State != RequestPending || r.LeaseClaim != "" || r.LiveJoins == nil || *r.LiveJoins != 0 || !r.FinishedAt.IsZero() || r.SupersededBy != "" {
		return false
	}
	// Only discount a single documented inconclusive attempt. Preserve the
	// receipt, count, retry timestamp and complete history in the actual record.
	if r.Attempts != 0 {
		if r.Attempts != 1 || r.FirstClaimedAt.IsZero() || !r.RetryQueuedAt.After(r.FirstClaimedAt) || (r.Reason != "timed_out" && r.Reason != "canceled") {
			return false
		}
		report, err := readResultReceipt(filepath.Join(filepath.Dir(s.Dir), "ci"), r.Receipt)
		req := report.Request
		if err != nil || report.Status != r.Reason || report.Profile != r.Profile || report.Subproject != r.Subproject || req == nil ||
			req.ID != r.ID || req.Root != r.Root || req.Head != r.Head || req.Base != r.Base || req.Attempt != r.Attempts ||
			report.Provenance == nil || report.Provenance.ProfileSHA256 != proof.Profile || report.Contract != proof.Contract {
			return false
		}
		if requireTimeoutOnly && !timeoutOnly(report.Steps) {
			return false
		}
		var start, end bool
		var holds []DrainAttempt
		for _, a := range r.DrainAttempts {
			switch {
			case !start && a.At.Equal(r.FirstClaimedAt) && a.Reason == "running" && a.Worker != nil && a.Worker.Attempt == 1:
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

// Keep automatic drain and submission separate from explicit migration. An
// optional replay may land on an already superseded integrated commit. Only
// follow its pre-existing, verified edge to the named keeper.
type replayLink struct {
	prior, via QueueRequestRecord
}

func (s RequestStore) linkReplays(ctx context.Context, keep QueueRequestRecord) (int, error) {
	if !replayIntent(keep) || keep.State != RequestPending {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := s.List(true)
	if err != nil {
		return 0, err
	}
	var candidates, bridges []QueueRequestRecord
	for _, r := range rows {
		if !replayScope(r, keep) {
			continue
		}
		if r.State == RequestPending && r.RequiredProfile == "" {
			candidates = append(candidates, r)
		} else if r.QueuePurpose == "optional" && r.ReplacementID() == keep.ID && r.targetGroup() && r.Attempts == 0 &&
			r.LiveJoins != nil && *r.LiveJoins == 0 && successorScope(r, keep) {
			bridges = append(bridges, r)
		}
	}
	if len(candidates) == 0 {
		return 0, nil
	}
	proof, ok := replayProfile(ctx, keep)
	if !ok || !s.replayPending(keep, proof) || !successorInputsAvailable(ctx, keep) ||
		keep.targetGroup() && targetContains(ctx, keep, keep.SupersedeBranch) != "" {
		return 0, nil
	}
	targets := []QueueRequestRecord{keep}
	for _, b := range bridges {
		if p, ok := replayProfile(ctx, b); ok && p == proof && replacementCovers(ctx, b, keep) {
			targets = append(targets, b)
		}
	}
	var links []replayLink
	for _, a := range candidates {
		if !s.replayPending(a, proof) {
			continue
		}
		for _, b := range targets {
			if !replayScope(a, b) || !exactReplay(ctx, a, b) {
				continue
			}
			if p, ok := replayProfile(ctx, a); ok && p == proof {
				links = append(links, replayLink{a, b})
			}
			break
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if len(links) == 0 {
		return 0, nil
	}
	return s.publishReplays(keep, links, proof)
}

// Re-read all participants before publishing any links. A concurrent join,
// claim, cancellation or receipt change must not consume the earlier request.
func (s RequestStore) publishReplays(keep QueueRequestRecord, links []replayLink, proof replayEvidence) (int, error) {
	lock, err := s.lock(true)
	if err != nil {
		return 0, err
	}
	defer releaseStoreLock(lock)
	unchanged := func(r QueueRequestRecord) bool {
		now, err := s.readRecord(r.ID)
		return err == nil && reflect.DeepEqual(now, r)
	}
	if !unchanged(keep) || !s.replayPending(keep, proof) {
		return 0, ErrRequestNotCancellable
	}
	for _, l := range links {
		if !unchanged(l.prior) || !unchanged(l.via) || !s.replayPending(l.prior, proof) {
			return 0, ErrRequestNotCancellable
		}
	}
	for _, l := range links {
		keep.CoverageBaseBound = keep.CoverageBaseBound || l.prior.CoverageBaseBound
		if first := l.prior.WaitStart(); first.Before(keep.WaitStart()) {
			keep.FirstQueuedAt = first
		}
	}
	keep.RequiredProfile, keep.RequiredContract = proof.Profile, proof.Contract
	if err := s.writeRecord(keep); err != nil {
		return 0, err
	}
	for i, l := range links {
		r := l.prior
		r.ManualReplay = true
		r.RequiredProfile, r.RequiredContract = proof.Profile, proof.Contract
		r.State, r.Reason, r.FinishedAt = RequestCancelled, "superseded", time.Now().UTC()
		r.SupersededBy = l.via.ID
		r.CancelDetail = "replaced by " + l.via.ID
		if err := s.writeRecord(r); err != nil {
			return i, err
		}
	}
	return len(links), nil
}
