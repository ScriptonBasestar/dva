package cirun

import (
	"context"
	"fmt"
	"reflect"
	"time"
)

const (
	HostOptionalHeavyLimit = 10
	heavyBacklogThreshold  = HostOptionalHeavyLimit
	sessionFullLimit       = 10
	sessionRepoFullLimit   = 3
)

// Count retained admissions across tasks, repositories and input changes.
// Session metadata is advisory and only limits new optional feedback.
func sessionFeedbackLimit(rows []QueueRequestRecord, rec QueueRequestRecord, source QueueSubmission, now time.Time) *IntakeResult {
	if !localOptionalFull(rec) || source.Kind != "ai_agent" || source.SessionID == "" {
		return nil
	}
	count, repo := 0, 0
	for i := range rows {
		r := &rows[i]
		if !localOptionalFull(*r) || r.UID != rec.UID || len(r.Submissions) == 0 {
			continue
		}
		first := r.Submissions[0]
		age := now.Sub(first.At)
		if first.Outcome == "recorded" && first.Kind == "ai_agent" && first.SessionID == source.SessionID && age >= 0 && age < 24*time.Hour {
			count++
			if rec.CommonDir != "" && r.CommonDir == rec.CommonDir {
				repo++
			}
		}
	}
	if count < sessionFullLimit && repo >= sessionRepoFullLimit {
		return &IntakeResult{State: RequestRejected, Reason: "session_repository_optional_full_limit", ExitCode: 2,
			Detail: fmt.Sprintf("AI session recorded %d optional full requests in this repository in the last 24 hours (limit %d). Check dva ci queue summary --json and consolidate at integration. Do not retry automatically.", repo, sessionRepoFullLimit)}
	}
	if count < sessionFullLimit {
		return nil
	}
	return &IntakeResult{
		State: RequestRejected, Reason: "session_optional_full_limit", ExitCode: 2,
		Detail: fmt.Sprintf("AI session recorded %d optional full requests in the last 24 hours (limit %d). Do not retry automatically.", count, sessionFullLimit),
	}
}

func localOptionalFull(r QueueRequestRecord) bool {
	return r.QueuePurpose == "optional" && r.Profile == "full" && r.Executor == "" && r.FederationScope == ""
}

type PendingConflict struct {
	ID           string `json:"request_id"`
	Profile      string `json:"profile"`
	Head         string `json:"head"`
	Task         string `json:"task,omitempty"`
	OtherSession bool   `json:"other_session,omitempty"`
}
type QueueCapacity struct {
	HostOptional   int               `json:"host_pending_optional_heavy"`
	HostLimit      int               `json:"host_optional_heavy_limit"`
	Repository     string            `json:"repository_local_id"`
	HostPending    int               `json:"host_pending_heavy"`
	Limit          int               `json:"limit"`
	Conflicts      []PendingConflict `json:"conflicts"`
	Action         string            `json:"action"`
	AutomaticRetry bool              `json:"automatic_retry"`
}

func limitedHeavy(r QueueRequestRecord) bool {
	return r.replaceablePurpose() && r.CommonDir != "" && r.EffectiveEstimate().Class == "heavy" && r.FederationScope == "" && r.Executor == ""
}

// Compute ancestry outside the lock. The admission decision consumes only
// unchanged candidates in the locked snapshot, after joins and direct hits.
func (s RequestStore) capacityAncestors(rec QueueRequestRecord) (map[string]QueueRequestRecord, map[string]coveredRequest, map[string]string) {
	// Bound light successors can also discharge proven obligations. They
	// never receive a heavy capacity credit or a declaration migration.
	light := rec.EffectiveEstimate().Class == "light" && rec.needsBoundReceipt() && rec.Executor == "" && rec.FederationScope == ""
	if (!limitedHeavy(rec) && !light) || !rec.replacementEnabled() || rec.Fresh {
		return nil, nil, nil
	}
	rows, err := s.List(false)
	if err != nil {
		return nil, nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if light {
		rec.State, rec.RequestedAt, rec.LiveJoins = RequestPending, time.Now().UTC(), new(uint64)
		return nil, s.coveragePlan(ctx, rows, rec), nil
	}
	return s.proveCapacity(ctx, rows, rec)
}

func (s RequestStore) proveCapacity(ctx context.Context, rows []QueueRequestRecord, rec QueueRequestRecord) (map[string]QueueRequestRecord, map[string]coveredRequest, map[string]string) {
	next := rec
	next.State = RequestPending
	next.RequestedAt = time.Now().UTC()
	next.LiveJoins = new(uint64)
	candidates := map[string]QueueRequestRecord{}
	migrations := map[string]string{}
	for i := range rows {
		r := &rows[i]
		if !limitedHeavy(*r) || r.ReplacementRetentionReason() != "requires_pair_verification" || r.Head == next.Head || !equalEnvStates(r.EnvFiles, next.EnvFiles) {
			continue
		}
		// A declaration-only migration must be provable before a second
		// request exists. Keep the untouched snapshot for the locked check.
		prior := *r
		if !prior.sameReplacementScope(next) && !prior.pendingTargetScope(next) {
			digest := admissionBaseProof(localQueueContext(ctx), prior, next)
			if digest == "" {
				continue
			}
			prior.BaseIndependent, prior.MigratedProfile = true, digest
			if !prior.sameReplacementScope(next) && !prior.pendingTargetScope(next) {
				continue
			}
		}
		if ctx.Err() != nil {
			continue
		}
		if r.SupersedeBranch != next.SupersedeBranch && targetContains(ctx, next, next.SupersedeBranch) != "" {
			continue
		}
		if replacementCovers(ctx, *r, next) && (!next.transferableRequired() || successorInputsAvailable(ctx, next)) {
			candidates[r.ID] = *r
			if !r.BaseIndependent && prior.BaseIndependent {
				migrations[r.ID] = prior.MigratedProfile
			}
		}
	}
	covered := s.coveragePlan(ctx, rows, next)
	for id := range candidates {
		delete(covered, id)
	}
	return candidates, covered, migrations
}

func admissionBaseProof(ctx context.Context, old, next QueueRequestRecord) string {
	if old.BaseIndependent || !next.BaseIndependent || old.Profile != "full" || next.Profile != "full" ||
		old.QueuePurpose != "optional" || next.QueuePurpose != "optional" || old.QueueSeries != "" || next.QueueSeries != "" ||
		old.CommonDir != next.CommonDir || old.UID != next.UID || !next.targetGroup() || !old.FirstQueuedAt.IsZero() ||
		(old.SupersedeBranch != next.SupersedeBranch && old.PendingTarget != next.SupersedeBranch) {
		return ""
	}
	m := map[string]string{}
	if pinnedBaseCheck(ctx, old, m) != "migrated" || m[old.ID] != next.RequiredProfile ||
		targetContains(ctx, next, next.SupersedeBranch) != "" || !successorInputsAvailable(ctx, next) {
		return ""
	}
	return m[old.ID]
}

func capacityDecision(rows []QueueRequestRecord, rec QueueRequestRecord, source QueueSubmission, proof map[string]QueueRequestRecord) (*IntakeResult, []QueueRequestRecord) {
	if !limitedHeavy(rec) {
		return nil, nil
	}
	c := QueueCapacity{Repository: rec.LocalCloneID(), HostLimit: HostOptionalHeavyLimit, Limit: 2, Action: "integrate_then_submit"}
	var retire []QueueRequestRecord
	optionalConflict := false
	for _, r := range rows {
		if r.State != RequestPending || r.EffectiveEstimate().Class != "heavy" {
			continue
		}
		c.HostPending++
		if r.QueuePurpose == "optional" && limitedHeavy(r) && r.UID == rec.UID {
			c.HostOptional++
		}
		if !limitedHeavy(r) || r.CommonDir != rec.CommonDir || r.UID != rec.UID {
			continue
		}
		if prior, ok := proof[r.ID]; ok && reflect.DeepEqual(prior, r) && r.RequestedAt.Before(time.Now()) {
			retire = append(retire, r)
			continue
		}
		optionalConflict = optionalConflict || r.QueuePurpose == "optional"
		item := PendingConflict{ID: r.ID, Profile: r.Profile, Head: r.Head}
		if len(r.Submissions) > 0 {
			origin := r.Submissions[0]
			item.Task = submissionLabel(origin.TaskID)
			item.OtherSession = source.SessionID != "" && origin.SessionID != "" && source.SessionID != origin.SessionID
		}
		c.Conflicts = append(c.Conflicts, item)
	}
	if c.HostPending >= heavyBacklogThreshold || rec.QueuePurpose == "optional" && optionalConflict {
		c.Limit = 1
	}
	if rec.QueuePurpose == "optional" && len(retire) == 0 && c.HostOptional >= c.HostLimit && len(c.Conflicts) < c.Limit {
		return &IntakeResult{Capacity: &c, State: RequestRejected, Reason: "host_pending_limit", ExitCode: 2, Detail: fmt.Sprintf("host optional heavy pending %d at or above limit %d. Do not retry automatically.", c.HostOptional, c.HostLimit)}, nil
	}
	if len(retire) > 0 || len(c.Conflicts) < c.Limit {
		return nil, retire
	}
	return &IntakeResult{Capacity: &c, State: RequestRejected, Reason: "repository_pending_limit", ExitCode: 2, Detail: fmt.Sprintf("replaceable heavy pending limit %d (host heavy pending %d). Integrate changes and submit one consolidated verification. Do not retry automatically.", c.Limit, c.HostPending)}, nil
}

// Only after a host refusal, examine older optional heavy pairs in request
// order. Never evict on age alone. The ordinary reconciler verifies ancestry,
// inputs and the locked snapshot. Bound the extra local Git work at intake.
func (s RequestStore) consolidateForSlot(ctx context.Context, rec QueueRequestRecord) (bool, error) {
	rows, err := s.List(false)
	if err != nil {
		return false, err
	}
	groups := map[reviewScope][]QueueRequestRecord{}
	var order []reviewScope
	for _, r := range rows {
		if r.State != RequestPending || r.UID != rec.UID || r.QueuePurpose != "optional" || !limitedHeavy(r) || r.QueueSeries != "" || r.QueuePolicy == "all" {
			continue
		}
		k := r.reviewScope()
		k.top = ""
		if len(groups[k]) == 0 {
			order = append(order, k)
		}
		groups[k] = append(groups[k], r)
	}
	scan, cancel := context.WithTimeout(localQueueContext(ctx), 3*time.Second)
	defer cancel()
	scanned := false
	for _, k := range order {
		if scan.Err() != nil {
			break
		}
		if len(groups[k]) < 2 {
			continue
		}
		scanned = true
		if err := s.reconcileOptional(scan, groups[k], "", nil); err != nil {
			return false, err
		}
	}
	return scanned, ctx.Err()
}
