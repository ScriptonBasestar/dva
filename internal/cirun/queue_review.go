package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"time"
)

// ReplacementID reads a direct successor from the queue snapshot. Older records
// only stored a display message. Never interpret owner-provided cancellation text.
func (r *QueueRequestRecord) ReplacementID() string {
	if r.State != RequestCancelled || r.Reason != "superseded" {
		return ""
	}
	id := r.SupersededBy
	if id == "" {
		var ok bool
		id, ok = strings.CutPrefix(r.CancelDetail, "replaced by ")
		if !ok {
			return ""
		}
	}
	if !ValidRequestID(id) || id == r.ID {
		return ""
	}
	return id
}

// QueueReview describes local history only. Even a proven ancestor may need its
// own receipt, since a request may explicitly pin a commit.
type QueueReview struct {
	PruneBlocker               string    `json:"prune_blocker,omitempty"`
	ReplacementRetentionReason string    `json:"replacement_retention_reason,omitempty"`
	RepositoryLocalID          string    `json:"repository_local_id,omitempty"`
	FinishedAt                 time.Time `json:"finished_at,omitzero"`
	Class                      string    `json:"estimated_class,omitempty"`
	NewerID                    string    `json:"newer_request_id,omitempty"`
	Relation                   string    `json:"relation,omitempty"`
}

type reviewScope struct {
	common, top, rel, config, keyConfig, profile, subproject, base, format string
	uid                                                                    int
}

// The manual backlog scan uses this coarse prefilter. A comparison base
// can only be waived by the pairwise check in sameReplacementScope.
// Public review groups still report exact comparison inputs.
func (r QueueRequestRecord) reviewScope() reviewScope {
	scope := r.exactReviewScope()
	if r.QueuePurpose == "optional" {
		scope.base = ""
	}
	return scope
}

func (r QueueRequestRecord) exactReviewScope() reviewScope {
	return reviewScope{r.CommonDir, r.Top, r.RelPath, r.ConfigPath, r.KeyConfigPath, r.Profile, r.Subproject, r.Base, r.ObjectFormat, r.UID}
}

// Scheduler holds before a claim are not executions. Retain visibility
// of older required candidates even when the host has been busy.
// This predicate is only for read-only comparison, never cancellation.
func (r QueueRequestRecord) unattempted() bool {
	for _, a := range r.DrainAttempts {
		resourceHold := a.Worker == nil && a.Mode == "" && resourcePreclaimHold(a.PreclaimHold)
		if r.QueuePurpose != "required" || (!a.beforeFocusClaim() && !resourceHold) {
			return false
		}
	}
	return r.State == RequestPending && !r.Fresh && r.Attempts == 0 && r.RetryQueuedAt.IsZero() &&
		r.FirstClaimedAt.IsZero() && !r.RequestedAt.IsZero() && r.LeaseClaim == ""
}

// ReviewQueue takes a request-ordered snapshot after List has released its lock.
// Compare only the latest pending head in each target group and then in each
// worktree and scope, in linear time and with a shared deadline for all local
// Git lookups.
func ReviewQueue(ctx context.Context, records []QueueRequestRecord) map[string]QueueReview {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	type reviewGroup struct {
		reviewScope
		target string
	}
	latest := make(map[reviewGroup]*QueueRequestRecord)
	out := make(map[string]QueueReview)
	for i := len(records) - 1; i >= 0; i-- {
		r := &records[i]
		if r.State != RequestPending {
			if !r.Live() && !r.FinishedAt.IsZero() {
				out[r.ID] = QueueReview{FinishedAt: r.FinishedAt}
			}
			continue
		}
		review := QueueReview{Class: r.EffectiveEstimate().Class,
			PruneBlocker: r.pruneBlocker(), ReplacementRetentionReason: r.ReplacementRetentionReason()}
		if filepath.IsAbs(r.CommonDir) {
			review.RepositoryLocalID = localCloneID(r.CommonDir)
		}
		out[r.ID] = review
		optionalBeforeClaim := r.QueuePurpose == "optional" && r.replaceableHistory()
		if !r.unattempted() && !optionalBeforeClaim {
			continue
		}
		groups := []reviewGroup{{reviewScope: r.exactReviewScope()}}
		if r.targetGroup() {
			group := reviewGroup{r.exactReviewScope(), r.SupersedeBranch}
			group.top = ""
			groups = []reviewGroup{group, groups[0]}
		} else if r.PendingTarget != "" {
			// Only look up the target. A branch tip must never become the
			// target group's newest candidate before integration.
			group := reviewGroup{r.exactReviewScope(), r.PendingTarget}
			group.top = ""
			if target := latest[group]; target != nil && r.pendingTargetScope(*target) {
				groups = append(groups, group)
			}
		}
		for _, k := range groups {
			newer := latest[k]
			if newer == nil {
				latest[k] = r
				continue
			}
			if review.Relation == "ancestor" || review.NewerID == newer.ID || r.Head == newer.Head ||
				!r.RequestedAt.Before(newer.RequestedAt) || !equalEnvStates(r.EnvFiles, newer.EnvFiles) {
				continue
			}
			relation := queueAncestry(ctx, r, newer.Head)
			if review.NewerID == "" || relation == "ancestor" {
				review.NewerID, review.Relation = newer.ID, relation
			}
		}
		out[r.ID] = review
	}
	return out
}

// supersededReplay reads the locked, request-ordered snapshot of a series or
// target group. Only durable successor links justify suppression, never
// free-form cancel text. Returning the original cancellation cannot certify
// another commit.
func supersededReplay(records []QueueRequestRecord, rec QueueRequestRecord) *QueueRequestRecord {
	for i := len(records) - 1; i >= 0; i-- {
		first := &records[i]
		if first.Key != rec.Key || !first.sameReplacementScope(rec) {
			continue
		}
		if first.Head != rec.Head || first.Fresh || !equalEnvStates(first.EnvFiles, rec.EnvFiles) {
			return nil
		}
		previous := first
		for j := i + 1; j < len(records); j++ {
			if previous.SupersededBy == "" || previous.ReplacementID() != previous.SupersededBy {
				return nil
			}
			next := &records[j]
			if next.ID != previous.SupersededBy {
				continue
			}
			if !previous.RequestedAt.Before(next.RequestedAt) || next.Fresh || next.Head == previous.Head ||
				!next.sameReplacementScope(rec) || !equalEnvStates(next.EnvFiles, rec.EnvFiles) {
				return nil
			}
			if next.Live() {
				return first
			}
			previous = next
		}
		return nil
	}
	return nil
}

// supersedePending runs only after the replacement is durable. Git runs
// outside the lock. A concurrent join, claim or cancellation invalidates the
// snapshot and preserves the old request.
func (s RequestStore) supersedePending(ctx context.Context, next QueueRequestRecord) error {
	if !next.replacementEnabled() || next.UID != os.Getuid() || !next.replaceableHistory() {
		return nil
	}
	records, err := s.List(false)
	if err != nil {
		return err
	}
	var candidates []QueueRequestRecord
	for _, r := range records {
		if (r.sameReplacementScope(next) || r.pendingTargetScope(next)) && r.replaceableHistory() &&
			r.RequestedAt.Before(next.RequestedAt) && r.Head != next.Head &&
			equalEnvStates(r.EnvFiles, next.EnvFiles) {
			candidates = append(candidates, r)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	proven := candidates[:0]
	checkedTarget, onTarget := false, false
	for i := range candidates {
		if candidates[i].SupersedeBranch != next.SupersedeBranch {
			if !checkedTarget {
				onTarget = targetContains(ctx, next, next.SupersedeBranch) == ""
				checkedTarget = true
			}
			if !onTarget {
				continue
			}
		}
		if replacementCovers(ctx, candidates[i], next) {
			proven = append(proven, candidates[i])
		}
	}
	if ctx.Err() != nil || len(proven) == 0 || (next.transferableRequired() && !successorInputsAvailable(ctx, next)) {
		return ctx.Err()
	}
	return s.cancelAncestors(next, proven)
}

func (s RequestStore) cancelAncestors(next QueueRequestRecord, proven []QueueRequestRecord) error {
	lock, err := s.lock(true)
	if err != nil {
		return err
	}
	defer releaseStoreLock(lock)
	return s.cancelAncestorsLocked(next, proven)
}

func (s RequestStore) cancelAncestorsLocked(next QueueRequestRecord, proven []QueueRequestRecord) error {
	return s.cancelProvenLocked(next, proven, nil)
}

func (s RequestStore) cancelProvenLocked(next QueueRequestRecord, proven []QueueRequestRecord, covered map[string]coveredRequest) error {
	return s.cancelWithMigrationsLocked(next, proven, covered, nil)
}

func (s RequestStore) cancelWithMigrationsLocked(next QueueRequestRecord, proven []QueueRequestRecord, covered map[string]coveredRequest, migrations map[string]string) error {
	current, err := s.readRecord(next.ID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, next) {
		return nil
	}
	for _, prior := range proven {
		r, err := s.readRecord(prior.ID)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(prior, r) || !r.RequestedAt.Before(current.RequestedAt) {
			continue
		}
		// Bind the successor before publishing the edge. Later branch-only
		// submissions and base changes must not take over inherited checks.
		c, inclusion := covered[r.ID]
		// Every inherited obligation must stay within its own retry limit.
		// Carry the tightest budget through subsequent pending replacements.
		current.InheritedAttempts = max(current.InheritedAttempts, r.InheritedAttempts)
		if c.edge.TimeoutRetry || r.InheritedAttempts > 0 {
			current.InheritedAttempts = max(current.InheritedAttempts, r.InheritedAttempts+r.Attempts)
		}
		if inclusion && !current.targetGroup() {
			current.promoteGroup(current.PendingTarget)
		}
		current.CoverageBaseBound = current.CoverageBaseBound || inclusion || r.CoverageBaseBound
		// The successor must inherit the oldest wait before its predecessor disappears.
		first := r.FirstQueuedAt
		if first.IsZero() {
			first = r.RequestedAt
		}
		if current.FirstQueuedAt.IsZero() || first.Before(current.FirstQueuedAt) {
			current.FirstQueuedAt = first
		}
		if !reflect.DeepEqual(current, next) {
			if err := s.writeRecord(current); err != nil {
				return err
			}
		}
		next = current
		// Preserve target replay without ever publishing an intermediate
		// pending record in a different group.
		if inclusion {
			// Preserve the original group for incoming same-profile and manual links.
			r.Coverage = &c.edge
		} else if r.SupersedeBranch != next.SupersedeBranch {
			r.promoteGroup(next.SupersedeBranch)
		}
		// Publish the verified profile binding together with the terminal
		// link, only after both original snapshots matched under the lock.
		if digest := migrations[r.ID]; digest != "" {
			r.BaseIndependent, r.MigratedProfile = true, digest
		}
		r.State, r.Reason = RequestCancelled, "superseded"
		r.SupersededBy = next.ID
		r.CancelDetail = fmt.Sprintf("replaced by %s", next.ID)
		r.FinishedAt = time.Now().UTC()
		if err := s.writeRecord(r); err != nil {
			return err
		}
	}
	return nil
}

func queueAncestry(ctx context.Context, older *QueueRequestRecord, head string) string {
	pattern := hexObjectName[older.ObjectFormat]
	if ctx.Err() != nil || !filepath.IsAbs(older.CommonDir) || pattern == nil || !pattern.MatchString(older.Head) || !pattern.MatchString(head) {
		return "unknown"
	}
	cmd := requestGit(ctx, "", "--no-replace-objects", "--no-lazy-fetch", "--git-dir="+older.CommonDir, "merge-base", "--is-ancestor", older.Head, head)
	err := cmd.Run()
	if err == nil {
		return "ancestor"
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "not_proven"
	}
	return "unknown"
}

// Supersede also accepts verified historical replays only on explicit keep.
func (s RequestStore) Supersede(ctx context.Context, id string, running bool) (int, error) {
	r, err := s.Get(id)
	if err != nil {
		return 0, err
	}
	if !running && replayIntent(r) {
		n, err := s.linkReplays(ctx, r)
		if err != nil {
			return 0, err
		}
		if n > 0 {
			if r.QueuePurpose == "required" {
				return 0, nil
			}
			// Keep normal optional ancestor handling in the same operation.
			// A retried keeper may qualify only for explicit replay.
			r, err = s.Get(id)
			if err != nil || r.State != RequestPending || r.Attempts != 0 {
				return 0, err
			}
		}
	}
	if !running && r.QueuePurpose == "optional" && r.QueueSeries == "" {
		if _, ok := backlogCandidate(ctx, r, map[string]string{}); ok {
			rows, err := s.List(false)
			if err != nil {
				return 0, err
			}
			return 0, s.reconcileOptional(ctx, rows, id, nil)
		}
	}
	if r.QueuePurpose != "optional" || r.ReplacementRetentionReason() != "requires_pair_verification" {
		return 0, ErrRequestNotCancellable
	}
	if err := s.supersedePending(ctx, r); err != nil {
		return 0, err
	}
	if running {
		return s.SupersedeRunning(ctx, id)
	}
	return 0, nil
}
