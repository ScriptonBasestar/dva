package cirun

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"time"
)

// Re-evaluate only an explicit target recorded at submission. Never infer
// coverage from a task name, source hint, worktree disappearance or age.
func targetCandidate(ctx context.Context, r QueueRequestRecord) (QueueRequestRecord, bool) {
	if r.QueuePurpose != "optional" || r.Fresh || r.Executor != "" || r.FederationScope != "" || r.QueueSeries != "" ||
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
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, r := range slices.Backward(records) {
		if ctx.Err() != nil {
			break
		}
		if r.PendingTarget == "" && !r.targetGroup() {
			continue
		}
		next, ok := targetCandidate(ctx, r)
		if !ok {
			continue
		}
		var proven []QueueRequestRecord
		for i := range records {
			prev := &records[i]
			if !prev.RequestedAt.Before(next.RequestedAt) || prev.Head == next.Head || prev.QueuePurpose != "optional" ||
				prev.ReplacementRetentionReason() != "requires_pair_verification" || (!prev.sameReplacementScope(next) && !prev.pendingTargetScope(next)) ||
				!equalEnvStates(prev.EnvFiles, next.EnvFiles) {
				continue
			}
			if queueAncestry(ctx, prev, next.Head) == "ancestor" {
				proven = append(proven, *prev)
			}
		}
		if len(proven) > 0 {
			if err := s.commitTargetRecheck(r, next, proven); err != nil {
				return err
			}
		}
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
		if other.ID == r.ID || other.State != RequestPending || !(r.sameReplacementScope(other) || r.pendingTargetScope(other) || other.pendingTargetScope(r)) || equalEnvStates(r.EnvFiles, other.EnvFiles) {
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
