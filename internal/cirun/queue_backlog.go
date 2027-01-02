package cirun

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// Save the former group on both sides of a promotion so an earlier
// branch-local predecessor can still resolve the same durable link.
func (r *QueueRequestRecord) promoteGroup(ref string) {
	if r.QueuePurpose == "optional" && strings.HasPrefix(r.SupersedeBranch, queueBranchPrefix) && strings.HasPrefix(ref, queueTargetRemote) {
		r.OriginalBranch = r.SupersedeBranch
	}
	r.SupersedeBranch, r.PendingTarget, r.ReplacementOff = ref, "", ""
}

// A required check may follow a newer pending candidate but never interrupt
// a running one. Only an explicit submission can override a profile pin.
func requiredPolicy(in IntakeRequest, p config.CIProfile, local bool) string {
	if in.Policy != "" {
		return in.Policy
	}
	if !local || p.QueueRequiredPolicy == "all" {
		return "all"
	}
	if p.QueueRequiredPolicy == "latest-pending" || p.QueueRequiredPolicy == "cumulative" {
		return "latest-pending"
	}
	if p.QueuePolicy == "all" || (p.QueueSupersedePending != nil && !*p.QueueSupersedePending) {
		return "all"
	}
	return "latest-pending"
}

// Eligibility for historical optional records is deliberately narrower
// than the policy for new submissions. Do not reinterpret older obligations.
func defaultLatest(p config.CIProfile) bool {
	return p.QueuePolicy == "" && p.QueueSupersedePending == nil && (p.Purpose == "" || p.Purpose == "feedback")
}

// Without a declared queue_target, use the attached primary checkout branch
// only if it tracks the same branch on origin. Never use submission metadata.
func primaryQueueTarget(ctx context.Context, common string) string {
	if !filepath.IsAbs(common) {
		return ""
	}
	git := func(args ...string) string {
		out, err := requestGitOutput(ctx, "", append([]string{"--git-dir=" + common}, args...)...)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}
	ref := git("symbolic-ref", "-q", "HEAD")
	name, ok := strings.CutPrefix(ref, queueBranchPrefix)
	if !ok || !config.PlainBranchName(name) || git("for-each-ref", "--format=%(upstream)", ref) != queueTargetRemote+name {
		return ""
	}
	return name
}

// Read the complete policy at the queued SHA, including overrides and
// modules, even when the original worktree has already been reclaimed.
func queuedConfig(ctx context.Context, r QueueRequestRecord) *config.Config {
	if !filepath.IsLocal(r.ConfigPath) || !filepath.IsAbs(r.CommonDir) || !filepath.IsAbs(r.Top) {
		return nil
	}
	read := func(path string) ([]byte, error) {
		rel, err := filepath.Rel(r.Top, path)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, fs.ErrInvalid
		}
		kind, data, err := headObject(ctx, r.CommonDir, r.Head, filepath.ToSlash(rel))
		if err != nil {
			return nil, err
		}
		switch kind {
		case "missing":
			return nil, fs.ErrNotExist
		case "blob":
			return data, nil
		default:
			return nil, fs.ErrInvalid
		}
	}
	c, err := config.Load(r.Root, config.FromFile(filepath.Join(r.Top, r.ConfigPath)), config.ForCIFrom(read))
	if err != nil || c.CI == nil {
		return nil
	}
	return c
}

func backlogPolicy(ctx context.Context, r QueueRequestRecord) (string, bool) {
	c := queuedConfig(ctx, r)
	if c == nil {
		return "", false
	}
	p, err := c.ResolveCIProfile(r.Profile)
	if err != nil || p.QueuePolicy == "all" || p.QueueSupersedePending != nil && !*p.QueueSupersedePending {
		return "", false
	}
	if r.QueuePolicy == "" && !defaultLatest(p) {
		return "", false
	}
	return c.CI.QueueTarget, true
}

// Normalize a copy only. Requiring the stored off reason excludes reruns,
// wait handoffs and legacy records whose original intent is unknown.
func backlogCandidate(ctx context.Context, r QueueRequestRecord, primary map[string]string) (QueueRequestRecord, bool) {
	if r.State != RequestPending || r.QueuePurpose != "optional" || r.Fresh || r.UID != os.Getuid() || r.QueueSeries != "" || r.Executor != "" || r.FederationScope != "" || r.QueuePolicy == "all" || r.Attempts != 0 || r.LiveJoins == nil || *r.LiveJoins != 0 {
		return r, false
	}
	// Recorded targets bind existing successor links and submission overrides.
	if r.targetGroup() || r.PendingTarget != "" {
		return targetCandidate(ctx, r)
	}
	switch r.ReplacementOff {
	case replacementOffPolicy, replacementOffNotTip, replacementOffNotInTarget, replacementOffTargetMissing, replacementOffTargetUnproven:
	case "":
		if !strings.HasPrefix(r.SupersedeBranch, queueBranchPrefix) || r.QueuePolicy != "latest-pending" && r.QueuePolicy != "latest-only" {
			return r, false
		}
	default:
		return r, false
	}
	if r.QueuePolicy == "" {
		copy := r
		copy.QueuePolicy = "latest-pending"
		if !copy.replaceableHistory() {
			return r, false
		}
	} else if !r.replaceableHistory() {
		return r, false
	}
	target, ok := backlogPolicy(ctx, r)
	if !ok {
		return r, false
	}
	if target == "" {
		target = inferredQueueTarget(ctx, r, primary)
	}
	if target == "" {
		return r, false
	}
	if r.QueuePolicy == "" {
		r.QueuePolicy = "latest-pending"
	}
	r.SupersedeBranch, r.PendingTarget = queueTargetRemote+target, ""
	r.ReplacementOff = ""
	return targetCandidate(ctx, r)
}

// Walk newest first. The old record is retained verbatim for the locked
// comparison. A concurrent claim or join always wins.
func (s RequestStore) reconcileOptional(ctx context.Context, rows []QueueRequestRecord, keep string, preview *ConsolidationPreview) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	primary := map[string]string{}
	type item struct{ before, after QueueRequestRecord }
	var candidates []item
	migrations := map[string]string{}
	groups := baseProofGroups(rows)
	for i := len(rows) - 1; i >= 0 && ctx.Err() == nil; i-- {
		r := rows[i]
		if keep != "" && len(candidates) == 0 && r.ID != keep {
			continue
		}
		if keep != "" && len(candidates) > 0 {
			a, b := r.reviewScope(), candidates[0].before.reviewScope()
			a.top, b.top = "", ""
			if a != b {
				continue
			}
		}
		scope := r.reviewScope()
		scope.top = ""
		check := ""
		if groups[scope] && r.State == RequestPending && r.QueuePurpose == "optional" && r.UID == os.Getuid() &&
			r.Executor == "" && r.FederationScope == "" && (preview != nil || r.QueuePolicy == "latest-pending" && r.QueueSeries == "") {
			check = pinnedBaseCheck(ctx, r, migrations)
			if preview != nil {
				policy := preview.Stored[r.ID]
				policy.BaseCheck = check
				preview.Stored[r.ID] = policy
			}
		}
		next, ok := backlogCandidate(ctx, r, primary)
		if ok {
			if check == "pinned" || check == "migrated" {
				next.BaseIndependent = true
				next.MigratedProfile = migrations[r.ID]
			}
			candidates = append(candidates, item{r, next})
		} else if r.ID == keep {
			return ErrRequestNotCancellable
		}
	}
	if keep != "" && len(candidates) == 0 && ctx.Err() == nil {
		return ErrRequestNotCancellable
	}
	removed := map[string]bool{}
	for i, v := range candidates {
		if ctx.Err() != nil {
			break
		}
		next := v.after
		if removed[next.ID] || keep != "" && next.ID != keep {
			continue
		}
		var old []QueueRequestRecord
		needProof := false
		for _, a := range candidates[i+1:] {
			prev := a.after
			if removed[prev.ID] || !prev.RequestedAt.Before(next.RequestedAt) || prev.Head == next.Head || !prev.sameReplacementScope(next) || !equalEnvStates(prev.EnvFiles, next.EnvFiles) {
				continue
			}
			if queueAncestry(ctx, &prev, next.Head) == "ancestor" {
				old = append(old, a.before)
				if (prev.Base != next.Base || prev.RequiredProfile != next.RequiredProfile && prev.MigratedProfile != "") && (!a.before.BaseIndependent || !v.before.BaseIndependent) {
					needProof = true
				}
			}
		}
		if len(old) == 0 || !successorInputsAvailable(ctx, next) || targetContains(ctx, next, next.SupersedeBranch) != "" {
			continue
		}
		if preview == nil {
			if needProof {
				ok, err := s.restoreBaseProof(&v.before, old, migrations)
				if err != nil {
					return err
				}
				if !ok {
					continue
				}
			} else {
				next.BaseIndependent = v.before.BaseIndependent
				next.MigratedProfile = v.before.MigratedProfile
			}
			if err := s.commitTargetRecheck(v.before, next, old); err != nil {
				return err
			}
		}
		for _, r := range old {
			removed[r.ID] = true
			if preview != nil {
				preview.Replacements[r.ID] = next.ID
				delete(preview.Retained, r.ID)
			}
		}
	}
	if ctx.Err() != nil {
		if preview != nil {
			preview.Incomplete = true
			return nil
		}
		// A drain handles cancellation at its loop boundary as a signal.
		// A manual request has no such loop and must report an incomplete scan.
		if keep != "" {
			return ctx.Err()
		}
	}
	return nil
}
