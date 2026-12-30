package cirun

import (
	"context"
	"fmt"
	"reflect"
	"time"
)

const heavyBacklogThreshold = 10

type PendingConflict struct {
	ID           string `json:"request_id"`
	Profile      string `json:"profile"`
	Head         string `json:"head"`
	Task         string `json:"task,omitempty"`
	OtherSession bool   `json:"other_session,omitempty"`
}
type QueueCapacity struct {
	Repository     string            `json:"repository_local_id"`
	HostPending    int               `json:"host_pending_heavy"`
	Limit          int               `json:"limit"`
	Conflicts      []PendingConflict `json:"conflicts"`
	Action         string            `json:"action"`
	AutomaticRetry bool              `json:"automatic_retry"`
}

func limitedHeavy(r QueueRequestRecord) bool {
	return r.QueuePurpose == "optional" && r.CommonDir != "" && r.EffectiveEstimate().Class == "heavy" && r.FederationScope == "" && r.Executor == ""
}

// Compute ancestry outside the lock. The admission decision consumes only
// unchanged candidates in the locked snapshot, after joins and direct hits.
func (s RequestStore) capacityAncestors(rec QueueRequestRecord) map[string]QueueRequestRecord {
	if !limitedHeavy(rec) || !rec.replacementEnabled() || rec.Fresh {
		return nil
	}
	rows, err := s.List(false)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	next := rec
	next.State = RequestPending
	next.RequestedAt = time.Now().UTC()
	next.LiveJoins = new(uint64)
	candidates := map[string]QueueRequestRecord{}
	for i := range rows {
		r := &rows[i]
		if !limitedHeavy(*r) || r.ReplacementRetentionReason() != "requires_pair_verification" || r.Head == next.Head ||
			(!r.sameReplacementScope(next) && !r.pendingTargetScope(next)) || !equalEnvStates(r.EnvFiles, next.EnvFiles) {
			continue
		}
		if r.SupersedeBranch != next.SupersedeBranch && targetContains(ctx, next, next.SupersedeBranch) != "" {
			continue
		}
		if replacementCovers(ctx, *r, next) && (!next.transferableRequired() || successorInputsAvailable(ctx, next)) {
			candidates[r.ID] = *r
		}
	}
	return candidates
}

func capacityDecision(rows []QueueRequestRecord, rec QueueRequestRecord, source QueueSubmission, proof map[string]QueueRequestRecord) (*IntakeResult, []QueueRequestRecord) {
	if !limitedHeavy(rec) {
		return nil, nil
	}
	c := QueueCapacity{Repository: rec.LocalCloneID(), Limit: 2, Action: "integrate_then_submit"}
	var retire []QueueRequestRecord
	for _, r := range rows {
		if r.State != RequestPending || r.EffectiveEstimate().Class != "heavy" {
			continue
		}
		c.HostPending++
		if !limitedHeavy(r) || r.CommonDir != rec.CommonDir || r.UID != rec.UID {
			continue
		}
		if prior, ok := proof[r.ID]; ok && reflect.DeepEqual(prior, r) && r.RequestedAt.Before(time.Now()) {
			retire = append(retire, r)
			continue
		}
		item := PendingConflict{ID: r.ID, Profile: r.Profile, Head: r.Head}
		if len(r.Submissions) > 0 {
			origin := r.Submissions[0]
			item.Task = submissionLabel(origin.TaskID)
			item.OtherSession = source.SessionID != "" && origin.SessionID != "" && source.SessionID != origin.SessionID
		}
		c.Conflicts = append(c.Conflicts, item)
	}
	if c.HostPending >= heavyBacklogThreshold {
		c.Limit = 1
	}
	if len(retire) > 0 || len(c.Conflicts) < c.Limit {
		return nil, retire
	}
	return &IntakeResult{Capacity: &c, State: RequestRejected, Reason: "repository_pending_limit", ExitCode: 2, Detail: fmt.Sprintf("optional heavy pending limit %d (host heavy pending %d). Integrate changes and submit one consolidated verification. Do not retry automatically.", c.Limit, c.HostPending)}, nil
}
