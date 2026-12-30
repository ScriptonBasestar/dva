package cirun

import (
	"context"
	"slices"
	"strings"
	"time"
)

// A target group is keyed by the commit's place in Git history, so it spans
// every worktree of one Git common directory. A branch group belongs to the
// checkout that submitted the branch tip.
const (
	queueTargetPrefix = "refs/remotes/"
	queueTargetRemote = queueTargetPrefix + "origin/"
	queueBranchPrefix = "refs/heads/"
)

// Reasons a recorded request has no automatic replacement. They are written at
// intake and never recomputed: an older record without one reports unknown.
const (
	replacementOffProtected      = "protected_purpose"
	replacementOffPolicy         = "policy_not_enabled"
	replacementOffRerunFresh     = "rerun_or_fresh"
	replacementOffWaitHandoff    = "wait_handoff"
	replacementOffPinned         = "pinned_without_latest_policy"
	replacementOffNotTip         = "not_branch_tip"
	replacementOffNotInTarget    = "not_in_target_and_not_branch_tip"
	replacementOffTargetMissing  = "target_ref_missing"
	replacementOffTargetUnproven = "target_lookup_failed"
	replacementOffUnknown        = "unknown"
)

var replacementOffMessages = map[string]string{
	replacementOffProtected:      "a pinned required or user request is kept",
	replacementOffPolicy:         "neither the profile nor the submission enables replacement",
	replacementOffRerunFresh:     "a rerun or fresh request is always kept",
	replacementOffWaitHandoff:    "a synchronous wait keeps its request",
	replacementOffPinned:         "a commit named with --head needs queue policy latest-pending or latest-only",
	replacementOffNotTip:         "the commit is not the tip of the current branch and ci.queue_target is not set",
	replacementOffNotInTarget:    "the commit is not in the local origin ref of ci.queue_target and is not the tip of the current branch",
	replacementOffTargetMissing:  "the local origin ref of ci.queue_target does not exist and the commit is not the tip of the current branch; run git fetch",
	replacementOffTargetUnproven: "Git could not check the local origin ref of ci.queue_target and the commit is not the tip of the current branch",
	replacementOffUnknown:        "the record does not state why replacement is off",
}

// QueueReplacement reports the replacement state stored in a request. Enabled
// means a newer commit of the group may replace it; RetainedBy names a fact
// that keeps this pending request anyway.
type QueueReplacement struct {
	BaseCheck  string `json:"base_check,omitempty"` // Pinned profile audit in consolidation previews only.
	Enabled    bool   `json:"enabled"`
	Group      string `json:"group,omitempty"`
	Name       string `json:"name,omitempty"`
	RetainedBy string `json:"retained_by,omitempty"`
	Reason     string `json:"reason,omitempty"`
	Message    string `json:"message,omitempty"`
}

// Replacement reads only the stored record. A live request returned for a
// repeated submission may be in another group than that submission.
func (r QueueRequestRecord) Replacement() QueueReplacement {
	if !r.replacementEnabled() {
		reason := r.ReplacementOff
		if replacementOffMessages[reason] == "" {
			reason = replacementOffUnknown
		}
		return QueueReplacement{Reason: reason, Message: replacementOffMessages[reason]}
	}
	out := QueueReplacement{Enabled: true}
	switch {
	case r.QueueSeries != "":
		out.Group, out.Name = "series", r.QueueSeries
	case r.targetGroup():
		out.Group, out.Name = "target", strings.TrimPrefix(r.SupersedeBranch, queueTargetPrefix)
	default:
		out.Group, out.Name = "branch", strings.TrimPrefix(r.SupersedeBranch, queueBranchPrefix)
	}
	if retained := r.ReplacementRetentionReason(); retained != "requires_pair_verification" {
		out.RetainedBy = retained
	}
	return out
}

func (r QueueRequestRecord) targetGroup() bool {
	return strings.HasPrefix(r.SupersedeBranch, queueTargetPrefix)
}

// replacementGroup selects the group of a request that may be replaced: the
// target branch when its local tracking ref contains the commit, else the
// branch the submitting checkout is at. It never fetches, and a failed lookup
// never joins a group.
func replacementGroup(ctx context.Context, rec QueueRequestRecord, target, branch string) (ref, off string) {
	off = replacementOffNotTip
	if target != "" {
		tracking := queueTargetRemote + target
		if off = targetContains(ctx, rec, tracking); off == "" {
			return tracking, ""
		}
	}
	if branch != "" {
		return branch, ""
	}
	return "", off
}

// targetContains returns "" when tracking contains the commit, else why it is
// not known to.
func targetContains(ctx context.Context, rec QueueRequestRecord, tracking string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// for-each-ref succeeds without output for a missing ref, unlike rev-parse.
	// It also lists refs below the name, so take only the exact one.
	out, err := requestGitOutput(ctx, "", "--git-dir="+rec.CommonDir, "for-each-ref", "--format=%(objectname) %(refname)", tracking)
	if err != nil {
		return replacementOffTargetUnproven
	}
	tip := ""
	for line := range strings.Lines(out) {
		if object, name, _ := strings.Cut(strings.TrimSpace(line), " "); name == tracking {
			tip = object
		}
	}
	if tip == "" {
		return replacementOffTargetMissing
	}
	switch queueAncestry(ctx, &rec, tip) {
	case "ancestor":
		return ""
	case "not_proven":
		return replacementOffNotInTarget
	default:
		return replacementOffTargetUnproven
	}
}

// pendingTargetScope only compares local replaceable requests. The caller must
// prove both target membership and ancestry before cancelling a branch request.
func (r QueueRequestRecord) pendingTargetScope(next QueueRequestRecord) bool {
	if r.PendingTarget == "" || r.PendingTarget != next.SupersedeBranch ||
		!strings.HasPrefix(r.SupersedeBranch, queueBranchPrefix) || !next.targetGroup() ||
		(r.QueuePolicy != "latest-pending" && r.QueuePolicy != "latest-only") ||
		(next.QueuePolicy != "latest-pending" && next.QueuePolicy != "latest-only") ||
		!r.replaceablePurpose() || !next.replaceablePurpose() ||
		r.Executor != "" || next.Executor != "" || r.FederationScope != "" || next.FederationScope != "" ||
		r.QueueSeries != "" || next.QueueSeries != "" ||
		r.ReplacementRetentionReason() != "requires_pair_verification" ||
		next.ReplacementRetentionReason() != "requires_pair_verification" {
		return false
	}
	r.SupersedeBranch, r.PendingTarget = r.PendingTarget, ""
	return r.sameReplacementScope(next)
}

// joinsTarget reports whether a repeated submission may move the live record
// to its target group: the same commit before and after integration. Only an
// unshared replaceable request still waiting in a branch group qualifies, so the
// move never drops the obligation of another submission.
func (r QueueRequestRecord) joinsTarget(rec QueueRequestRecord) bool {
	if !r.replaceablePurpose() || !rec.replaceablePurpose() || r.UID != rec.UID || r.Head != rec.Head ||
		!rec.targetGroup() || !strings.HasPrefix(r.SupersedeBranch, queueBranchPrefix) ||
		r.ReplacementRetentionReason() != "requires_pair_verification" {
		return false
	}
	moved := r
	if r.transferableRequired() && r.PendingTarget != rec.SupersedeBranch {
		return false
	}
	moved.SupersedeBranch, moved.PendingTarget = rec.SupersedeBranch, ""
	return moved.sameReplacementScope(rec) && equalEnvStates(r.EnvFiles, rec.EnvFiles)
}

// equalEnvStates compares what the request key holds for each declaration, in
// order. The absolute path differs between worktrees with the same inputs; a
// file outside the worktree already has its absolute path as Location.
func equalEnvStates(a, b []RequestEnvFile) bool {
	return slices.EqualFunc(a, b, func(x, y RequestEnvFile) bool {
		return x.Location == y.Location && x.Present == y.Present && x.Digest == y.Digest
	})
}
