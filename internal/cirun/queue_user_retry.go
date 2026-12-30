package cirun

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func isUserPin(r QueueRequestRecord) bool {
	return localReplayInputs(r) && r.QueuePurpose == "user" && r.QueuePolicy == "all" &&
		r.StagedTree == "" && r.StagedParent == "" && r.ExpectedKey == "" && r.ExpectedGeneration == 0 &&
		r.ReplacementOff == replacementOffProtected && r.SupersedeBranch == "" && r.PendingTarget == ""
}

// Only an exact profile on a later integrated descendant can continue a
// user retry. Neither a rebase heuristic nor the presence of a pass suffices.
func userRetryProfile(ctx context.Context, a, b QueueRequestRecord) (config.CIProfile, replayEvidence, bool) {
	if !isUserPin(a) || !isUserPin(b) || a.ID == b.ID || a.Head == b.Head || !a.RequestedAt.Before(b.RequestedAt) ||
		a.exactReviewScope() != b.exactReviewScope() || !equalEnvStates(a.EnvFiles, b.EnvFiles) ||
		a.LiveJoins == nil || *a.LiveJoins != 0 || a.LeaseClaim != "" || a.Attempts != 1 || a.Receipt == "" ||
		queueAncestry(ctx, &a, b.Head) != "ancestor" {
		return config.CIProfile{}, replayEvidence{}, false
	}
	ca, cb := queuedConfig(ctx, a), queuedConfig(ctx, b)
	pa, from, ok := evidenceProfile(a, ca)
	pb, to, valid := evidenceProfile(b, cb)
	if !ok || !valid || from != to || !coversChecks(pa, pb) {
		return config.CIProfile{}, replayEvidence{}, false
	}
	target := func(r QueueRequestRecord, c *config.Config) string {
		if c.CI.QueueTarget != "" {
			return c.CI.QueueTarget
		}
		return inferredQueueTarget(ctx, r, nil)
	}
	ref := target(b, cb)
	return pb, to, ref != "" && ref == target(a, ca) && targetContains(ctx, b, queueTargetRemote+ref) == "" && ctx.Err() == nil
}

func (s RequestStore) userSourceReceipt(a QueueRequestRecord, proof replayEvidence) bool {
	report, err := readResultReceipt(filepath.Join(filepath.Dir(s.Dir), "ci"), a.Receipt)
	if err != nil || report.Provenance == nil || report.Provenance.ProfileSHA256 != proof.Profile || report.Contract != proof.Contract {
		return false
	}
	if a.State == RequestFail {
		return eligibleResult(a) && matchesResult(a, report)
	}
	req := report.Request
	return (report.Status == "canceled" || report.Status == "timed_out") && (a.State == RequestCancelled || a.Reason == report.Status || a.RetryReason == report.Status) &&
		!a.FirstClaimedAt.IsZero() && a.RetryQueuedAt.After(a.FirstClaimedAt) &&
		report.Profile == a.Profile && report.Subproject == a.Subproject && req != nil && req.ID == a.ID && req.Attempt == a.Attempts && req.Head == a.Head && req.Base == a.Base && req.Root == a.Root
}

// LinkUserRetry is opt-in for one named pair. Revalidate both snapshots
// under the store lock. Pin the keeper first. If the source write fails,
// the retry remains pending and the keeper still requires its own receipt.
func (s RequestStore) LinkUserRetry(ctx context.Context, prior, keep string) error {
	a, err := s.Get(prior)
	if err != nil {
		return err
	}
	b, err := s.Get(keep)
	if err != nil {
		return err
	}
	if (a.State != RequestPending && a.State != RequestFail) || a.UserRetryTo != "" || a.SupersededBy != "" ||
		b.State != RequestPending || b.LeaseClaim != "" || b.Attempts != 0 || b.Receipt != "" || b.LiveJoins == nil || *b.LiveJoins != 0 ||
		b.ContinuesFailure != "" || b.UserRetryTo != "" || b.SupersededBy != "" || !b.FinishedAt.IsZero() {
		return ErrRequestNotCancellable
	}
	_, proof, ok := userRetryProfile(ctx, a, b)
	if !ok {
		return errors.New("user retry requires matching local user pins, comparison inputs, profile and integrated ancestry")
	}
	lock, err := s.lock(true)
	if err != nil {
		return err
	}
	defer releaseStoreLock(lock)
	for _, r := range []QueueRequestRecord{a, b} {
		current, err := s.readRecord(r.ID)
		if err != nil || !reflect.DeepEqual(current, r) {
			return ErrRequestNotCancellable
		}
	}
	if !s.userSourceReceipt(a, proof) || ctx.Err() != nil {
		return errors.New("missing or mismatched prior user receipt")
	}
	b.RequiredProfile, b.RequiredContract = proof.Profile, proof.Contract
	if a.State == RequestFail {
		rows, err := s.readAll()
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.ContinuesFailure == a.ID {
				return ErrRequestNotCancellable
			}
		}
		b.ContinuesFailure = a.ID
		return s.writeRecord(b)
	}
	if err := s.writeRecord(b); err != nil {
		return err
	}
	a.State, a.Reason, a.FinishedAt = RequestCancelled, "superseded", time.Now().UTC()
	a.SupersededBy, a.UserRetryTo = b.ID, b.ID
	a.CancelDetail = "replaced by " + b.ID
	return s.writeRecord(a)
}

// Build the reverse index at most once per lookup. Only traverse explicitly
// recorded pairs, including when an intermediate retry itself failed.
func (s RequestStore) followUserRetries(ctx context.Context, a QueueRequestRecord, out *QueueResolution, bindings map[string]string) (reconnectMatch, bool) {
	var last reconnectMatch
	var afterFailure map[string]string
	for a.State == RequestFail || a.State == RequestCancelled {
		if ctx.Err() != nil {
			return reconnectMatch{}, false
		}
		id := a.UserRetryTo
		if a.State == RequestFail {
			if afterFailure == nil {
				rows, err := s.List(true)
				if err != nil {
					return reconnectMatch{}, false
				}
				afterFailure = make(map[string]string)
				for _, row := range rows {
					if prior := row.ContinuesFailure; prior != "" {
						if _, duplicate := afterFailure[prior]; duplicate {
							afterFailure[prior] = ""
							continue
						}
						afterFailure[prior] = row.ID
					}
				}
			}
			var found bool
			id, found = afterFailure[a.ID]
			if !found {
				break
			}
		} else if a.ReplacementID() != id {
			return reconnectMatch{}, false
		}
		if id == "" || bindings[id] != "" {
			return reconnectMatch{}, false
		}
		b, key, err := s.GetBound(id)
		if err != nil || !b.needsBoundReceipt() || (a.State == RequestFail && b.ContinuesFailure != a.ID) {
			return reconnectMatch{}, false
		}
		p, proof, ok := userRetryProfile(ctx, a, b)
		if !ok || !s.userSourceReceipt(a, proof) {
			return reconnectMatch{}, false
		}
		last = reconnectMatch{b, key, proof, p.Steps}
		bindings[id] = key
		out.Chain = append(out.Chain, id)
		a = b
	}
	return last, true
}
