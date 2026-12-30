package cirun

import (
	"context"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// A profile name or an apparently harmless wrapper cannot prove what nested
// tools consume. Require an explicit declaration or a declaration-only diff.
func pinnedBaseCheck(ctx context.Context, r QueueRequestRecord, migrations map[string]string) string {
	if r.BaseIndependent {
		return "recorded"
	}
	ctx = localQueueContext(ctx)
	c := queuedConfig(ctx, r)
	if c == nil {
		return "unavailable"
	}
	p, err := c.ResolveCIProfile(r.Profile)
	if err != nil {
		return "unavailable"
	}
	if p.QueueBaseRequired || p.QueuePrepare != nil && strings.Contains(*p.QueuePrepare, "DVA_BASE") {
		return "base_required"
	}
	for _, step := range p.Steps {
		_, set := step.Environment["DVA_BASE"]
		if set || strings.Contains(step.Run, "DVA_BASE") || step.Condition != nil && strings.Contains(step.Condition.Run, "DVA_BASE") ||
			step.Reuse != nil && slices.Contains(step.Reuse.Environment, "DVA_BASE") {
			return "base_input"
		}
	}
	proof := "pinned"
	if p.QueueBaseIndependent == nil {
		if r.Profile != "full" || r.QueuePolicy != "latest-pending" || r.QueueSeries != "" ||
			!r.FirstQueuedAt.IsZero() || r.CoverageBaseBound || r.RequiredProfile == "" || len(p.ExternalGitInputs) != 0 || !declarationOnly(ctx, r, c, p) {
			return "undeclared"
		}
		proof = "migrated"
	} else if !*p.QueueBaseIndependent {
		return "policy"
	}
	if p.Fresh || p.Purpose != "" && p.Purpose != "feedback" || p.QueuePolicy == "all" ||
		p.QueueSupersedePending != nil && !*p.QueueSupersedePending || r.QueuePolicy != "latest-pending" || r.QueueSeries != "" {
		return "policy"
	}
	if r.RequiredProfile != "" {
		if r.Base != "" && bindComparisonBase(p) != nil {
			return "unavailable"
		}
		digest, err := resolvedProfileDigest(Options{Profile: p})
		if err != nil || digest != r.RequiredProfile || c.CI.Contract != r.RequiredContract {
			return "profile_mismatch"
		}
	}
	if proof == "migrated" {
		declared := true
		p.QueueBaseIndependent = &declared
		digest, err := resolvedProfileDigest(Options{Profile: p})
		if err != nil {
			return "unavailable"
		}
		migrations[r.ID] = digest
	}
	return proof
}

// Look at the most recent config change on the verified integration ref.
// Compare the entire tree, including modes and gitlinks: a matching command
// alone does not cover scripts, tools, or indirect configuration inputs.
func declarationOnly(ctx context.Context, r QueueRequestRecord, c *config.Config, p config.CIProfile) bool {
	target := c.CI.QueueTarget
	if target == "" {
		target = inferredQueueTarget(ctx, r, nil)
	}
	if !config.PlainBranchName(target) || target == "HEAD" {
		return false
	}
	ref := queueTargetRemote + target
	if r.targetGroup() && r.SupersedeBranch != ref || r.PendingTarget != "" && r.PendingTarget != ref {
		return false
	}
	git := func(args ...string) string {
		cmd := requestGit(ctx, "", append([]string{"--git-dir=" + r.CommonDir, "--literal-pathspecs"}, args...)...)
		out, err := boundedOutput(cmd, 1<<20)
		if err != nil {
			return ""
		}
		return string(out)
	}
	tip := strings.TrimSpace(git("show-ref", "--verify", "--hash", ref))
	if queueAncestry(ctx, &r, tip) != "ancestor" {
		return false
	}
	later := r
	later.Head = strings.TrimSpace(git("log", "-1", "--format=%H", tip, "--", r.ConfigPath))
	if later.Head == r.Head || queueAncestry(ctx, &r, later.Head) != "ancestor" {
		return false
	}
	raw := git("diff-tree", "-r", "-z", "--no-renames", "--ignore-submodules=none", "--raw", r.Head, later.Head, "--")
	meta, path, ok := strings.Cut(raw, "\x00")
	if !ok || path != r.ConfigPath+"\x00" || !strings.HasPrefix(meta, ":100644 100644 ") || !strings.HasSuffix(meta, " M") {
		return false
	}
	old := git("cat-file", "blob", r.Head+":"+r.ConfigPath)
	updated := git("cat-file", "blob", later.Head+":"+r.ConfigPath)
	if old == "" || !onlyBaseDeclaration(old, updated) {
		return false
	}
	next := queuedConfig(ctx, later)
	if next == nil || next.CI.Contract != c.CI.Contract {
		return false
	}
	q, err := next.ResolveCIProfile(r.Profile)
	if err != nil || q.QueueBaseIndependent == nil || !*q.QueueBaseIndependent {
		return false
	}
	q.QueueBaseIndependent = nil
	return reflect.DeepEqual(p, q)
}

func onlyBaseDeclaration(old, updated string) bool {
	for line := range strings.Lines(updated) {
		if strings.TrimSpace(line) == "queue_base_independent: true" && strings.TrimPrefix(updated, line) == old {
			return true
		}
		if !strings.HasPrefix(old, line) {
			return false
		}
		old, updated = old[len(line):], updated[len(line):]
	}
	return false
}

// Read each relevant revision at most once per backlog scan. Only consider
// groups with differing bases. A preview must not write back any evidence.
func baseProofGroups(rows []QueueRequestRecord) map[reviewScope]bool {
	bases := map[reviewScope]string{}
	groups := map[reviewScope]bool{}
	for i := range rows {
		r := &rows[i]
		if r.State != RequestPending || r.QueuePurpose != "optional" || r.Profile != "full" || r.UID != os.Getuid() || r.Executor != "" || r.FederationScope != "" {
			continue
		}
		k := r.reviewScope()
		k.top = ""
		if base, ok := bases[k]; ok && base != r.Base {
			groups[k] = true
		}
		bases[k] = r.Base
	}
	return groups
}

// Persist only the independently verified bits for an already proven pair.
// Existing cancellation and result lookup recheck the durable records.
func (s RequestStore) restoreBaseProof(before *QueueRequestRecord, old []QueueRequestRecord, migrations map[string]string) (bool, error) {
	lock, err := s.lock(true)
	if err != nil {
		return false, err
	}
	defer releaseStoreLock(lock)
	records := []*QueueRequestRecord{before}
	for i := range old {
		if old[i].Base != before.Base || old[i].RequiredProfile != before.RequiredProfile && migrations[old[i].ID] != "" {
			records = append(records, &old[i])
		}
	}
	for _, snapshot := range records {
		current, err := s.readRecord(snapshot.ID)
		if err != nil || !reflect.DeepEqual(current, *snapshot) {
			return false, err
		}
	}
	for _, snapshot := range records {
		if !snapshot.BaseIndependent {
			snapshot.BaseIndependent = true
			snapshot.MigratedProfile = migrations[snapshot.ID]
			if err := s.writeRecord(*snapshot); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}
