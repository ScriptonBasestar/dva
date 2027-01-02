package cirun

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// QueueResolution is successor feedback, never a receipt for the original SHA.
// Direct evidence stays under the actual execution's ID and binding.
type QueueResolution struct {
	Version           int          `json:"version"`
	RequestID         string       `json:"request_id"`
	State             string       `json:"state"`
	EffectiveResult   string       `json:"effective_result"`
	Satisfied         bool         `json:"satisfied"`
	ResolvedRequestID string       `json:"resolved_request_id,omitempty"`
	ResolvedHead      string       `json:"resolved_head,omitempty"`
	ReconnectedFrom   string       `json:"reconnected_from,omitempty"`
	Chain             []string     `json:"replacement_chain"`
	Evidence          *QueueResult `json:"evidence,omitempty"`
}

func successorScope(a, b QueueRequestRecord) bool {
	if !a.replaceablePurpose() || !b.replaceablePurpose() || a.Fresh || b.Fresh ||
		a.FederationScope != "" || b.FederationScope != "" || a.Executor != "" || b.Executor != "" ||
		a.SupersededBy != b.ID || a.ReplacementID() != b.ID || !a.RequestedAt.Before(b.RequestedAt) ||
		a.Head == b.Head || !equalEnvStates(a.EnvFiles, b.EnvFiles) {
		return false
	}
	// Only follow an existing ID link. Never broaden grouping for a new submission.
	if a.QueuePurpose == "optional" && b.QueuePurpose == "optional" && a.PendingTarget == "" &&
		strings.HasPrefix(a.SupersedeBranch, queueBranchPrefix) && a.SupersedeBranch == b.OriginalBranch && b.targetGroup() {
		b.SupersedeBranch = b.OriginalBranch
		return a.sameReplacementScope(b)
	}
	return coveredScope(a, b)
}

// A branch request may stay in its original group when its successor is
// promoted to the declared target. Accept only that exact target on replay.
func coveredScope(a, b QueueRequestRecord) bool {
	if a.PendingTarget != "" && a.PendingTarget == b.SupersedeBranch && b.targetGroup() &&
		(a.QueuePolicy == "latest-pending" || a.QueuePolicy == "latest-only") && a.QueueSeries == "" && a.replaceablePurpose() && b.replaceablePurpose() && (b.QueuePolicy == "latest-pending" || b.QueuePolicy == "latest-only") && a.Executor == "" && a.FederationScope == "" {
		a.SupersedeBranch, a.PendingTarget = a.PendingTarget, ""
	}
	return a.sameReplacementScope(b)
}

// ResolveSuccessor verifies durable links and can recover a cancelled endpoint. Git runs outside the store lock.
// Recheck every record binding after Git, then verify the receipt under that same lock. A changed
// snapshot cannot establish coverage. A nil result denotes a direct request.
func (s RequestStore) ResolveSuccessor(ctx context.Context, id string) *QueueResolution {
	r, binding, err := s.GetBound(id)
	if err != nil || !r.HasSuccessorLookup() {
		return nil
	}
	out := &QueueResolution{Version: 4, RequestID: id, State: r.State, EffectiveResult: "unresolved", Chain: []string{id}}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bindings := map[string]string{id: binding}
	var predecessors []QueueRequestRecord
	var manual replayEvidence
	var covered []config.CIStep
	var recovered reconnectMatch
	// Direct lookup eligibility applies only at entry. A verified incoming
	// edge also authorizes recovery through an otherwise private cancellation.
	for r.State == RequestCancelled && r.UserRetryTo == "" {
		if r.cancelledTarget() {
			var ok bool
			recovered, ok = s.reconnect(ctx, r, manual)
			if !ok || bindings[recovered.record.ID] != "" {
				return out
			}
			r, covered = recovered.record, recovered.steps
			bindings[r.ID] = recovered.binding
			out.Chain = append(out.Chain, r.ID)
			break
		}
		nextID := r.ReplacementID()
		if nextID == "" || nextID != r.SupersededBy || bindings[nextID] != "" || ctx.Err() != nil {
			return out
		}
		next, key, err := s.GetBound(nextID)
		if err != nil {
			return out
		}
		if r.Coverage != nil {
			dst, ok := r.Coverage.verify(ctx, r, next)
			if !ok || manual.Profile != "" && r.Coverage.From != manual {
				return out
			}
			manual, covered = r.Coverage.To, dst.Steps
		} else if r.ManualReplay {
			proof, ok := replayProfile(ctx, r)
			if !ok || r.RequiredProfile == "" || !replayScope(r, next) || !exactReplay(ctx, r, next) {
				return out
			}
			manual = proof
		} else if !successorScope(r, next) || !replacementCovers(ctx, r, next) {
			return out
		}
		if manual.Profile != "" && r.Coverage == nil {
			p, ok := replayProfile(ctx, next)
			if !ok || p != manual || next.Base != r.Base || next.QueuePurpose != r.QueuePurpose {
				return out
			}
		}
		predecessors = append(predecessors, r)
		bindings[nextID] = key
		out.Chain = append(out.Chain, nextID)
		r = next
	}
	// Explicit pins are a separate suffix. Never use their eligibility to
	// decide whether the preceding automatic chain can be traversed.
	if isUserPin(r) && (r.State == RequestFail || r.UserRetryTo != "") {
		last, valid := s.followUserRetries(ctx, r, out, bindings)
		if !valid {
			return out
		}
		if last.binding != "" {
			recovered = last
			r, covered = last.record, last.steps
		} else if r.ID == id {
			return nil
		}
	}
	if recovered.binding == "" && manual.Profile != "" && !r.needsBoundReceipt() {
		return out
	}
	// Old custom profiles have neither a recorded fingerprint nor a
	// built-in standard entrypoint. Recover the binding only for this
	// lookup, before taking the lock. Keep every on-disk record intact.
	if recovered.binding == "" && r.State == RequestPass && !r.needsBoundReceipt() && r.QueuePurpose == "optional" {
		switch r.Profile {
		case "dev", "commit", "integrate", "full":
		default:
			var ok bool
			r, covered, ok = legacyNamedBinding(ctx, predecessors, r)
			if !ok {
				return out
			}
		}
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
	for _, prior := range predecessors {
		if prior.Coverage == nil || !prior.Coverage.TimeoutRetry {
			continue
		}
		// Recheck the original timeout receipt, never treat it as a pass.
		// Restore only the pending fields changed by publishing this edge.
		prior.State, prior.Reason = RequestPending, prior.RetryReason
		prior.SupersededBy, prior.CancelDetail = "", ""
		prior.FinishedAt, prior.Coverage = time.Time{}, nil
		if !s.cumulativePending(prior) {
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
		if recovered.binding != "" && (report.Provenance == nil || report.Provenance.ProfileSHA256 != recovered.proof.Profile || report.Contract != recovered.proof.Contract) {
			return out
		}
		if r.State == RequestPass {
			valid := successorPass(r, report)
			if recovered.binding != "" {
				valid = boundSuccessorPass(r.Profile, report, recovered.proof)
			}
			if !valid || len(covered) > 0 && !coveredStepsPassed(covered, report) {
				return out
			}
		}
		evidence = &QueueResult{Version: 1, RequestID: r.ID, Binding: bindings[r.ID], Outcome: report.Status, Attempt: r.Attempts, AttemptID: report.ID}
	}
	if recovered.binding != "" {
		out.ReconnectedFrom = out.Chain[len(out.Chain)-2]
	}
	out.ResolvedRequestID, out.ResolvedHead = r.ID, r.Head
	out.EffectiveResult, out.Satisfied, out.Evidence = r.State, r.State == RequestPass, evidence
	return out
}

func legacyNamedBinding(ctx context.Context, prior []QueueRequestRecord, last QueueRequestRecord) (QueueRequestRecord, []config.CIStep, bool) {
	var proof replayEvidence
	var steps []config.CIStep
	for _, row := range append(prior, last) {
		if row.QueuePurpose != "optional" || row.Profile != last.Profile || row.RequiredProfile != "" ||
			row.RequiredContract != "" || row.Base != last.Base || row.ManualReplay || row.Coverage != nil {
			return last, nil, false
		}
		// Empty policy predates latest-pending. This is evidence for
		// an existing link only, never permission to publish a new one.
		if row.QueuePolicy == "" {
			row.QueuePolicy = "latest-pending"
		}
		p, current, ok := checkedProfile(row, queuedConfig(ctx, row))
		if !ok || current.Contract != config.StandardCIContract || proof.Profile != "" && current != proof || !coversChecks(p, p) {
			return last, nil, false
		}
		proof, steps = current, p.Steps
	}
	last.RequiredProfile, last.RequiredContract = proof.Profile, proof.Contract
	last.QueuePolicy = "latest-pending"
	return last, steps, true
}

// Standard satisfaction alone allows skipped steps. An inherited profile
// needs a complete, unambiguous result for every unconditional check.
func coveredStepsPassed(steps []config.CIStep, report Report) bool {
	if len(steps) == 0 || len(steps) != len(report.Steps) {
		return false
	}
	names := make(map[string]bool, len(steps))
	for _, step := range steps {
		names[step.Name] = true
	}
	for _, step := range report.Steps {
		if !names[step.Name] || step.Status != "succeeded" || step.UnverifiedExitCode != 0 || step.SkipReason != "" || step.LaunchFailed {
			return false
		}
		delete(names, step.Name)
	}
	return len(names) == 0
}

func successorPass(r QueueRequestRecord, report Report) bool {
	if r.needsBoundReceipt() {
		return boundSuccessorPass(r.Profile, report, replayEvidence{r.RequiredProfile, r.RequiredContract})
	}
	standard := standardEvidence(r, report)
	return standard != nil && standard.Satisfied && standard.Scope == "full" && standard.ContractRevision == config.StandardCIContractRevision
}

func boundSuccessorPass(profile string, report Report, proof replayEvidence) bool {
	if len(proof.Profile) != 64 || report.Provenance == nil || report.Provenance.ProfileSHA256 != proof.Profile || report.Contract != proof.Contract || len(report.Steps) == 0 {
		return false
	}
	if report.Contract == "" {
		if report.Satisfied != nil || report.Scope != "" || report.Entrypoint != "" || report.ContractRevision != "" {
			return false
		}
		for _, step := range report.Steps {
			if step.Status != "succeeded" {
				return false
			}
		}
		return true
	}
	if !matchesCIContractEvidence(report, Options{Contract: config.StandardCIContract, Entrypoint: profile, Scope: "full"}) || !*report.Satisfied {
		return false
	}
	completeCIContractEvidence(&report)
	return *report.Satisfied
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
		keep[r.ID] = keep[r.ID] || r.Live() || !finished.Before(cutoff) || (r.SupersededBy != "" && keep[r.ReplacementID()])
		if keep[r.ID] && r.ContinuesFailure != "" {
			keep[r.ContinuesFailure] = true
		}
	}
	for _, r := range records {
		if keep[r.ID] && r.SupersededBy != "" && r.ReplacementID() != "" {
			keep[r.SupersededBy] = true
		}
	}
	return keep
}

// A verified terminal successor can satisfy only a repeat of this transferable
// request. A newer direct request always takes precedence.
func (s RequestStore) completedSuccessor(ctx context.Context, rec QueueRequestRecord) *IntakeResult {
	r, err := s.LastByKey(rec.Key)
	if err != nil || r == nil || r.ReplacementID() == "" || r.Head != rec.Head || !coveredScope(*r, rec) || !equalEnvStates(r.EnvFiles, rec.EnvFiles) {
		return nil
	}
	resolved := s.ResolveSuccessor(ctx, r.ID)
	if resolved == nil || resolved.Evidence == nil || resolved.ReconnectedFrom != "" {
		return nil
	}
	return &IntakeResult{Record: r, Resolution: resolved, Intake: IntakeFinished, State: r.State, Reason: r.Reason, ExitCode: RequestStateExit(resolved.EffectiveResult)}
}
