package cirun

import (
	"context"
	"os"
	"reflect"
	"slices"
	"strings"
)

// A profile name or an apparently harmless wrapper cannot prove what nested
// tools consume. Only restore an explicit declaration at the request's SHA.
func pinnedBaseCheck(ctx context.Context, r QueueRequestRecord) string {
	if r.BaseIndependent {
		return "recorded"
	}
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
	if p.QueueBaseIndependent == nil {
		return "undeclared"
	}
	if !*p.QueueBaseIndependent || p.Fresh || p.Purpose != "" && p.Purpose != "feedback" || p.QueuePolicy == "all" ||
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
	return "pinned"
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
func (s RequestStore) restoreBaseProof(before *QueueRequestRecord, old []QueueRequestRecord) (bool, error) {
	lock, err := s.lock(true)
	if err != nil {
		return false, err
	}
	defer releaseStoreLock(lock)
	records := []*QueueRequestRecord{before}
	for i := range old {
		if old[i].Base != before.Base {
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
			if err := s.writeRecord(*snapshot); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}
