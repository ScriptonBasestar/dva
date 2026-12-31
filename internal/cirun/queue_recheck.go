package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Re-evaluate only an explicit target recorded at submission. Never infer
// coverage from a task name, source hint, worktree disappearance or age.
func targetCandidate(ctx context.Context, r QueueRequestRecord) (QueueRequestRecord, bool) {
	if !r.replaceablePurpose() || r.Fresh || r.Executor != "" || r.FederationScope != "" || r.QueueSeries != "" ||
		(r.QueuePolicy != "latest-pending" && r.QueuePolicy != "latest-only") ||
		r.ReplacementRetentionReason() != "requires_pair_verification" {
		return r, false
	}
	ref := r.SupersedeBranch
	if !r.targetGroup() {
		if !strings.HasPrefix(r.SupersedeBranch, queueBranchPrefix) {
			return r, false
		}
		ref = r.PendingTarget
	}
	if !strings.HasPrefix(ref, queueTargetRemote) || targetContains(ctx, r, ref) != "" {
		return r, false
	}
	r.SupersedeBranch, r.PendingTarget = ref, ""
	return r, true
}

func (s RequestStore) recheckTargets(ctx context.Context) error {
	records, err := s.List(false)
	if err != nil {
		return err
	}
	return s.walkTargets(ctx, records, nil)
}

type ConsolidationPreview struct {
	ExpiresAt       map[string]time.Time        `json:"expires_at,omitempty"`
	Integrated      []batchPreview              `json:"integrated_candidates,omitempty"`
	BatchIncomplete bool                        `json:"integrated_scan_incomplete,omitempty"`
	Before          int                         `json:"pending_before"`
	After           int                         `json:"pending_after"`
	Saved           int                         `json:"estimated_runs_saved"`
	Replacements    map[string]string           `json:"replacements"`
	Stored          map[string]QueueReplacement `json:"stored_replacement"`
	Retained        map[string]string           `json:"retained"`
	Incomplete      bool                        `json:"incomplete"`
}

func (s RequestStore) PreviewConsolidation(ctx context.Context) (ConsolidationPreview, error) {
	ctx = localQueueContext(ctx)
	rows, err := s.List(false)
	doc := ConsolidationPreview{Stored: map[string]QueueReplacement{}, Replacements: map[string]string{}, Retained: map[string]string{}}
	if err != nil {
		return doc, err
	}
	visitOptionalRetention(ctx, rows, func(id, reason string) { doc.Retained[id] = reason })
	for _, r := range rows {
		if r.State != RequestPending {
			doc.Retained[r.ID] = "running"
			continue
		}
		deadline, err := r.expirationDeadline()
		if err != nil {
			return doc, err
		}
		if !deadline.IsZero() {
			if doc.ExpiresAt == nil {
				doc.ExpiresAt = make(map[string]time.Time)
			}
			doc.ExpiresAt[r.ID] = deadline.UTC()
		}
		doc.Before++
		doc.Stored[r.ID] = r.Replacement()
		if r.QueuePurpose == "optional" {
			continue
		}
		reason := r.ReplacementRetentionReason()
		if reason == "requires_pair_verification" {
			reason = "no_proven_target_successor"
		}
		doc.Retained[r.ID] = reason
	}
	err = s.walkTargets(ctx, rows, &doc)
	doc.Saved = len(doc.Replacements)
	doc.After = doc.Before - doc.Saved
	if err == nil && !doc.Incomplete {
		s.previewIntegrated(ctx, rows, &doc)
	}
	return doc, err
}

func (s RequestStore) walkTargets(ctx context.Context, records []QueueRequestRecord, preview *ConsolidationPreview) error {
	if err := s.recheckCoverage(ctx, records, preview); err != nil {
		return err
	}
	if err := s.reconcileOptional(ctx, records, "", preview); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, r := range slices.Backward(records) {
		if ctx.Err() != nil {
			if preview != nil {
				preview.Incomplete = true
			}
			break
		}
		if preview != nil && preview.Replacements[r.ID] != "" {
			continue
		}
		if r.QueuePurpose == "optional" || r.PendingTarget == "" && !r.targetGroup() {
			continue
		}
		next, ok := targetCandidate(ctx, r)
		if !ok {
			continue
		}
		var proven []QueueRequestRecord
		for i := range records {
			prev := &records[i]
			if !prev.RequestedAt.Before(next.RequestedAt) || prev.Head == next.Head || !prev.replaceablePurpose() ||
				prev.ReplacementRetentionReason() != "requires_pair_verification" || (!prev.sameReplacementScope(next) && !prev.pendingTargetScope(next)) ||
				!equalEnvStates(prev.EnvFiles, next.EnvFiles) {
				continue
			}
			if replacementCovers(ctx, *prev, next) {
				proven = append(proven, *prev)
			}
		}
		if len(proven) > 0 && successorInputsAvailable(ctx, next) {
			if preview != nil {
				for _, prior := range proven {
					if preview.Replacements[prior.ID] == "" {
						preview.Replacements[prior.ID] = next.ID
						delete(preview.Retained, prior.ID)
					}
				}
				continue
			}
			if err := s.commitTargetRecheck(r, next, proven); err != nil {
				return err
			}
		}
	}
	if preview != nil && ctx.Err() != nil {
		preview.Incomplete = true
	}
	return nil
}

// Promote the successor and retire its proven ancestors under one store lock.
// A concurrent join, claim, cancellation or input change wins.
func (s RequestStore) commitTargetRecheck(before, next QueueRequestRecord, proven []QueueRequestRecord) error {
	lock, err := s.lock(true)
	if err != nil {
		return err
	}
	defer releaseStoreLock(lock)
	current, err := s.readRecord(before.ID)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(current, before) {
		return nil
	}
	if before.SupersedeBranch != next.SupersedeBranch {
		current.promoteGroup(next.SupersedeBranch)
		next.OriginalBranch = current.OriginalBranch
		if err := s.writeRecord(next); err != nil {
			return err
		}
	}
	return s.cancelAncestorsLocked(next, proven)
}

// DifferingEnvFiles reports locations only, never contents or digests.
func (s RequestStore) DifferingEnvFiles(r QueueRequestRecord) (map[string][]string, error) {
	if r.State != RequestPending || !r.replacementEnabled() {
		return nil, nil
	}
	records, err := s.List(false)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, other := range records {
		if other.ID == r.ID || other.State != RequestPending || (!r.sameReplacementScope(other) && !r.pendingTargetScope(other) && !other.pendingTargetScope(r)) || equalEnvStates(r.EnvFiles, other.EnvFiles) {
			continue
		}
		var paths []string
		for i := 0; i < max(len(r.EnvFiles), len(other.EnvFiles)); i++ {
			if i < len(r.EnvFiles) && i < len(other.EnvFiles) && equalEnvStates(r.EnvFiles[i:i+1], other.EnvFiles[i:i+1]) {
				continue
			}
			for _, files := range [][]RequestEnvFile{r.EnvFiles, other.EnvFiles} {
				if i < len(files) && !slices.Contains(paths, files[i].Location) {
					paths = append(paths, files[i].Location)
				}
			}
		}
		out[other.ID] = paths
	}
	return out, nil
}

// refusedEnvDifferences names the kept requests for a submission refused by a
// pending limit. It has no record, so compare what would have been stored. The
// refusal stands even when this lookup fails.
func (s RequestStore) refusedEnvDifferences(rec QueueRequestRecord) map[string][]string {
	rec.State, rec.LiveJoins, rec.RequestedAt = RequestPending, new(uint64), time.Now().UTC()
	differences, err := s.DifferingEnvFiles(rec)
	if err != nil {
		return nil
	}
	return differences
}

// A removed checkout cannot supply a present ignored input. Verify ordinary
// blobs in the common object store without following symlinks or fetching.
func successorInputsAvailable(ctx context.Context, r QueueRequestRecord) bool {
	_, err := os.Lstat(r.Top)
	removed := errors.Is(err, fs.ErrNotExist)
	if err != nil && !removed {
		return false
	}
	for _, f := range r.EnvFiles {
		if !removed && !f.Pinned {
			info, err := os.Stat(f.Path)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return false
			}
			if err == nil && !info.Mode().IsRegular() {
				return false
			}
			state, err := measureEnvFile(r.Top, f.Path, err == nil)
			if err != nil || state.Location != f.Location || state.Present != f.Present || state.Digest != f.Digest {
				return false
			}
			continue
		}
		if !filepath.IsLocal(f.Location) || filepath.Join(r.Top, filepath.FromSlash(f.Location)) != f.Path {
			return false
		}
		gitDir := "--git-dir=" + r.CommonDir
		entry, err := requestGitOutput(ctx, "", "--no-replace-objects", "--no-lazy-fetch", gitDir, "--literal-pathspecs", "ls-tree", "-z", r.Head, "--", f.Location)
		if err != nil {
			return false
		}
		if !f.Present {
			if entry != "" {
				return false
			}
			continue
		}
		if !strings.HasPrefix(entry, "100644 blob ") && !strings.HasPrefix(entry, "100755 blob ") {
			return false
		}
		data, err := requestGit(ctx, "", "--no-replace-objects", "--no-lazy-fetch", gitDir, "cat-file", "blob", r.Head+":"+f.Location).Output()
		sum := sha256.Sum256(data)
		if err != nil || hex.EncodeToString(sum[:]) != f.Digest {
			return false
		}
	}
	return true
}
