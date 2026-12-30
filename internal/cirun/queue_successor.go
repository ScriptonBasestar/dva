package cirun

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// QueueResolution is optional feedback, never a receipt for the original SHA.
// Direct evidence stays under the actual execution's ID and binding.
type QueueResolution struct {
	Version           int          `json:"version"`
	RequestID         string       `json:"request_id"`
	State             string       `json:"state"`
	EffectiveResult   string       `json:"effective_result"`
	Satisfied         bool         `json:"satisfied"`
	ResolvedRequestID string       `json:"resolved_request_id,omitempty"`
	ResolvedHead      string       `json:"resolved_head,omitempty"`
	Chain             []string     `json:"replacement_chain"`
	Evidence          *QueueResult `json:"evidence,omitempty"`
}

func successorScope(a, b QueueRequestRecord) bool {
	if a.QueuePurpose != "optional" || b.QueuePurpose != "optional" || a.Fresh || b.Fresh ||
		a.FederationScope != "" || b.FederationScope != "" || a.Executor != "" || b.Executor != "" ||
		a.SupersededBy != b.ID || a.ReplacementID() != b.ID || !a.RequestedAt.Before(b.RequestedAt) ||
		a.Head == b.Head || !equalEnvStates(a.EnvFiles, b.EnvFiles) {
		return false
	}
	return coveredScope(a, b)
}

// A branch request may stay in its original group when its successor is
// promoted to the declared target. Accept only that exact target on replay.
func coveredScope(a, b QueueRequestRecord) bool {
	if a.PendingTarget != "" && a.PendingTarget == b.SupersedeBranch && b.targetGroup() &&
		(a.QueuePolicy == "latest-pending" || a.QueuePolicy == "latest-only") && a.QueueSeries == "" && a.QueuePurpose == "optional" && b.QueuePurpose == "optional" && (b.QueuePolicy == "latest-pending" || b.QueuePolicy == "latest-only") && a.Executor == "" && a.FederationScope == "" {
		a.SupersedeBranch = a.PendingTarget
	}
	return a.sameReplacementScope(b)
}

// ResolveSuccessor follows durable links only. Git runs outside the store lock.
// Recheck every record binding after Git, then verify the receipt under that same lock. A changed
// snapshot cannot establish coverage. A nil result denotes a direct request.
func (s RequestStore) ResolveSuccessor(ctx context.Context, id string) *QueueResolution {
	r, binding, err := s.GetBound(id)
	if err != nil || r.State != RequestCancelled || r.Reason != "superseded" {
		return nil
	}
	out := &QueueResolution{Version: 4, RequestID: id, State: r.State, EffectiveResult: "unresolved", Chain: []string{id}}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bindings := map[string]string{id: binding}
	for r.State == RequestCancelled {
		nextID := r.ReplacementID()
		if nextID == "" || nextID != r.SupersededBy || bindings[nextID] != "" || ctx.Err() != nil {
			return out
		}
		next, key, err := s.GetBound(nextID)
		if err != nil || !successorScope(r, next) || queueAncestry(ctx, &r, next.Head) != "ancestor" {
			return out
		}
		bindings[nextID] = key
		out.Chain = append(out.Chain, nextID)
		r = next
	}
	lock, err := s.lock(false)
	if err != nil || lock == nil {
		return out
	}
	defer releaseStoreLock(lock)
	for key, want := range bindings {
		var got string
		if _, err := s.readRecordBound(key, &got); err != nil || got != want {
			return out
		}
	}
	var evidence *QueueResult
	if !r.Live() {
		if !eligibleResult(r) {
			return out
		}
		report, err := readResultReceipt(filepath.Join(filepath.Dir(s.Dir), "ci"), r.Receipt)
		if err != nil || !matchesResult(r, report) {
			return out
		}
		if r.State == RequestPass {
			standard := standardEvidence(r, report)
			if standard == nil || !standard.Satisfied || standard.Scope != "full" || standard.ContractRevision != config.StandardCIContractRevision {
				return out
			}
		}
		evidence = &QueueResult{Version: 1, RequestID: r.ID, Binding: bindings[r.ID], Outcome: report.Status, Attempt: r.Attempts, AttemptID: report.ID}
	}
	out.ResolvedRequestID, out.ResolvedHead = r.ID, r.Head
	out.EffectiveResult, out.Satisfied, out.Evidence = r.State, r.State == RequestPass, evidence
	return out
}

// Keep the complete chain until the final record ages out. A broken chain
// follows ordinary retention. Process newest first to propagate protection.
func retainSuccessors(records []QueueRequestRecord, cutoff time.Time) map[string]bool {
	keep := make(map[string]bool)
	for _, r := range slices.Backward(records) {
		finished := r.FinishedAt
		if finished.IsZero() {
			finished = r.RequestedAt
		}
		keep[r.ID] = r.Live() || !finished.Before(cutoff) || (r.SupersededBy != "" && keep[r.ReplacementID()])
	}
	for _, r := range records {
		if keep[r.ID] && r.SupersededBy != "" && r.ReplacementID() != "" {
			keep[r.SupersededBy] = true
		}
	}
	return keep
}

// A verified terminal successor can satisfy only a repeat of this optional
// request. A newer direct request always takes precedence.
func (s RequestStore) completedSuccessor(ctx context.Context, rec QueueRequestRecord) *IntakeResult {
	r, err := s.LastByKey(rec.Key)
	if err != nil || r == nil || r.ReplacementID() == "" || r.Head != rec.Head || !coveredScope(*r, rec) || !equalEnvStates(r.EnvFiles, rec.EnvFiles) {
		return nil
	}
	resolved := s.ResolveSuccessor(ctx, r.ID)
	if resolved == nil || resolved.Evidence == nil {
		return nil
	}
	return &IntakeResult{Record: r, Resolution: resolved, Intake: IntakeFinished, State: r.State, Reason: r.Reason, ExitCode: RequestStateExit(resolved.EffectiveResult)}
}
