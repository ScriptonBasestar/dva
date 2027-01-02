package cirun

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// Compare the executable declarations after expanding uses and binding the
// comparison base. Additional prerequisites are safe only with a complete
// successful receipt. Do not guess command equivalence from shell text.
func coversChecks(old, next config.CIProfile) bool {
	if len(old.Steps) == 0 || len(next.Steps) < len(old.Steps) ||
		old.Kind != next.Kind || !reflect.DeepEqual(old.QueuePrepare, next.QueuePrepare) ||
		!reflect.DeepEqual(old.ToolJobs, next.ToolJobs) || !slices.Equal(old.Locks, next.Locks) ||
		old.QueueRequiresDocker != next.QueueRequiresDocker || !slices.Equal(old.QueueJUnit, next.QueueJUnit) {
		return false
	}
	byName := make(map[string]config.CIStep, len(next.Steps))
	for _, step := range next.Steps {
		if step.Condition != nil || step.ChildCI != "" || step.SelectionOnly || step.Reuse != nil || step.TargetPattern != "" {
			return false
		}
		byName[step.Name] = step
	}
	for _, want := range old.Steps {
		got, ok := byName[want.Name]
		if !ok {
			return false
		}
		for _, dep := range want.DependsOn {
			if !requiresStep(byName, got, dep) {
				return false
			}
		}
		want.DependsOn, got.DependsOn = nil, nil
		if !reflect.DeepEqual(want, got) {
			return false
		}
	}
	return true
}

// An intermediate unconditional prerequisite preserves the original order.
// This proves dependency reachability only. The matching step declarations
// and the successful successor receipt remain mandatory.
func requiresStep(steps map[string]config.CIStep, step config.CIStep, name string) bool {
	todo := slices.Clone(step.DependsOn)
	seen := map[string]bool{}
	for len(todo) > 0 {
		n := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if n == name {
			return true
		}
		if !seen[n] {
			seen[n] = true
			todo = append(todo, steps[n].DependsOn...)
		}
	}
	return false
}

func integratedScope(a, b QueueRequestRecord) bool {
	if !replayIntent(a) || !replayIntent(b) || !a.RequestedAt.Before(b.RequestedAt) || b.QueuePolicy != "latest-pending" || !b.needsBoundReceipt() ||
		a.QueuePurpose == "required" && b.QueuePurpose != "required" || !equalEnvStates(a.EnvFiles, b.EnvFiles) {
		return false
	}
	x, y := a.exactReviewScope(), b.exactReviewScope()
	x.top, y.top, x.profile, y.profile = "", "", "", ""
	// A prior inherited comparison must stay fixed. Otherwise both
	// revisions must have opted in independently, even across profiles.
	if independentBases(a, b) {
		x.base, y.base = "", ""
	}
	return x == y
}

func coverageTarget(r QueueRequestRecord) string {
	if r.targetGroup() {
		return r.SupersedeBranch
	}
	return r.PendingTarget
}

// Existing target bindings survive subsequent checkout changes. Older
// records without one must independently resolve the same integration ref.
func coverageSource(ctx context.Context, r QueueRequestRecord, ref string) (config.CIProfile, replayEvidence, bool) {
	c := queuedConfig(ctx, r)
	p, e, ok := checkedProfile(r, c)
	if !ok || !strings.HasPrefix(ref, queueTargetRemote) {
		return config.CIProfile{}, replayEvidence{}, false
	}
	target := coverageTarget(r)
	if target == "" {
		name := c.CI.QueueTarget
		if name == "" {
			name = inferredQueueTarget(ctx, r, nil)
		}
		if name == "" {
			return config.CIProfile{}, replayEvidence{}, false
		}
		target = queueTargetRemote + name
	}
	return p, e, target == ref
}

// Prefer ancestry. For an integrated rebase use an exact single-parent
// delta on the candidate's history and retain the witness for lookup.
// A bounded search miss leaves the request alone.
func integratedWitness(ctx context.Context, a, b QueueRequestRecord) string {
	switch queueAncestry(ctx, &a, b.Head) {
	case "ancestor":
		return a.Head
	case "not_proven":
	default:
		return ""
	}
	if exactReplay(ctx, a, b) {
		return b.Head
	}
	git := func(args ...string) (string, error) {
		return requestGitOutput(ctx, "", append([]string{"--no-replace-objects", "--no-lazy-fetch", "--literal-pathspecs", "--git-dir=" + a.CommonDir}, args...)...)
	}
	paths, err := git("diff-tree", "--no-commit-id", "--no-renames", "--name-only", "-r", "-z", a.Head)
	path, _, ok := strings.Cut(paths, "\x00")
	if err != nil || !ok || path == "" {
		return ""
	}
	commits, err := git("rev-list", "-16", "--no-merges", b.Head, "--", path)
	if err != nil {
		return ""
	}
	for id := range strings.FieldsSeq(commits) {
		candidate := b
		candidate.Head = id
		if exactReplay(ctx, a, candidate) {
			return id
		}
	}
	return ""
}

func witnessCovers(ctx context.Context, a, b QueueRequestRecord, witness string) bool {
	via := b
	via.Head = witness
	return queueAncestry(ctx, &via, b.Head) == "ancestor" && (witness == a.Head || exactReplay(ctx, a, via))
}

// A coverage edge captures the target decision at publication. Lookup
// verifies both pinned declarations and the Git witness without consulting
// whichever branch the primary checkout happens to track later.
type coverageEdge struct {
	Target       string         `json:"target"`
	Witness      string         `json:"witness"`
	From         replayEvidence `json:"from"`
	To           replayEvidence `json:"to"`
	TimeoutRetry bool           `json:"timeout_retry,omitempty"`
}

func (edge coverageEdge) verify(ctx context.Context, prior, next QueueRequestRecord) (config.CIProfile, bool) {
	if !next.targetGroup() || edge.Target != next.SupersedeBranch || !strings.HasPrefix(edge.Target, queueTargetRemote) ||
		prior.ManualReplay || (!integratedScope(prior, next) && !cumulativeScope(prior, next)) || !witnessCovers(ctx, prior, next, edge.Witness) {
		return config.CIProfile{}, false
	}
	if ref := coverageTarget(prior); ref != "" && ref != edge.Target {
		return config.CIProfile{}, false
	}
	src, p, ok := checkedProfile(prior, queuedConfig(ctx, prior))
	if !ok || p != edge.From {
		return config.CIProfile{}, false
	}
	dst, q, ok := checkedProfile(next, queuedConfig(ctx, next))
	if !ok || q != edge.To || p.Contract != q.Contract {
		return config.CIProfile{}, false
	}
	if edge.TimeoutRetry || !integratedScope(prior, next) {
		if edge.TimeoutRetry && (src.QueuePrepare != nil || dst.QueuePrepare != nil || prior.Attempts != 1 ||
			prior.RetryReason != "timed_out" || next.InheritedAttempts < prior.InheritedAttempts+prior.Attempts) {
			return config.CIProfile{}, false
		}
		return dst, edge.Witness == prior.Head && cumulativeCovers(ctx, prior, next, src, dst)
	}
	return dst, coversChecks(src, dst)
}

type coveredRequest struct {
	prior QueueRequestRecord
	edge  coverageEdge
}

// Look for additional obligations beyond the existing equal-profile rules.
// Expensive Git/config reads run outside the queue lock. A target is always
// a pending, independently bound request, never a bare branch update.
func (s RequestStore) coveragePlan(ctx context.Context, rows []QueueRequestRecord, next QueueRequestRecord) map[string]coveredRequest {
	if !next.needsBoundReceipt() || next.QueuePolicy != "latest-pending" || !replayIntent(next) ||
		next.ReplacementRetentionReason() != "requires_pair_verification" || next.State != RequestPending {
		return nil
	}
	ref := coverageTarget(next)
	if !strings.HasPrefix(ref, queueTargetRemote) {
		return nil
	}
	var possible []QueueRequestRecord
	for _, a := range rows {
		if a.State != RequestPending || (!integratedScope(a, next) && !cumulativeScope(a, next)) || a.Key == next.Key || a.LiveJoins == nil || *a.LiveJoins != 0 {
			continue
		}
		// A legacy required request without transfer metadata is only eligible
		// with a recorded fixed comparison base or a verified manual binding.
		if a.QueuePurpose == "required" && a.QueuePolicy == "" && a.RequiredProfile == "" && a.Base == "" {
			continue
		}
		if a.Attempts != 0 && !a.needsBoundReceipt() {
			continue
		}
		possible = append(possible, a)
	}
	if len(possible) == 0 || targetContains(ctx, next, ref) != "" || !successorInputsAvailable(ctx, next) {
		return nil
	}
	dst, b, ok := coverageSource(ctx, next, ref)
	if !ok {
		return nil
	}
	plan := map[string]coveredRequest{}
	for _, a := range possible {
		if ctx.Err() != nil {
			break
		}
		src, p, ok := coverageSource(ctx, a, ref)
		if !ok || p.Contract != b.Contract {
			continue
		}
		if !integratedScope(a, next) || a.Attempts != 0 && sameRangeGroup(a, next) && src.QueueRequiredPolicy == "cumulative" {
			if a.Attempts != 0 && (src.QueuePrepare != nil || dst.QueuePrepare != nil) {
				continue
			}
			if s.cumulativePending(a) && cumulativeCovers(ctx, a, next, src, dst) {
				plan[a.ID] = coveredRequest{a, coverageEdge{Target: ref, Witness: a.Head, From: p, To: b, TimeoutRetry: a.Attempts != 0}}
			}
			continue
		}
		if !s.replayPending(a, p) || !coversChecks(src, dst) {
			continue
		}
		if w := integratedWitness(ctx, a, next); w != "" {
			// Only direct ancestry and direct required replays can use
			// the ordinary link. Intermediate replays need a stored edge.
			direct := w == a.Head || w == next.Head && a.transferableRequired() && next.transferableRequired()
			if direct && a.Profile == next.Profile && a.QueuePurpose == next.QueuePurpose && a.RequiredProfile == next.RequiredProfile &&
				a.ReplacementRetentionReason() == "requires_pair_verification" && (a.sameReplacementScope(next) || a.pendingTargetScope(next)) {
				continue
			}
			plan[a.ID] = coveredRequest{a, coverageEdge{Target: ref, Witness: w, From: p, To: b}}
		}
	}
	return plan
}

// Consume proofs only against unchanged snapshots. Re-read any retry
// receipt under the lock before using it for capacity or cancellation.
func (s RequestStore) coveredRows(rows []QueueRequestRecord, plan map[string]coveredRequest) []QueueRequestRecord {
	if len(plan) == 0 {
		return nil
	}
	var verified []QueueRequestRecord
	for _, r := range rows {
		if c, ok := plan[r.ID]; ok && reflect.DeepEqual(c.prior, r) && s.replayPendingWith(r, c.edge.From, c.edge.TimeoutRetry) {
			verified = append(verified, r)
		}
	}
	return verified
}

func (s RequestStore) recheckCoverage(ctx context.Context, rows []QueueRequestRecord, preview *ConsolidationPreview) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for _, next := range slices.Backward(rows) {
		if ctx.Err() != nil {
			if preview != nil {
				preview.Incomplete = true
			}
			break
		}
		if preview != nil && preview.Replacements[next.ID] != "" {
			continue
		}
		plan := s.coveragePlan(ctx, rows, next)
		if len(plan) == 0 {
			continue
		}
		if preview != nil {
			for id := range plan {
				if preview.Replacements[id] == "" {
					preview.Replacements[id] = next.ID
					delete(preview.Retained, id)
				}
			}
			continue
		}
		if err := s.commitCoverage(next, plan); err != nil {
			return err
		}
	}
	return nil
}

func (s RequestStore) commitCoverage(next QueueRequestRecord, plan map[string]coveredRequest) error {
	lock, err := s.lock(true)
	if err != nil {
		return err
	}
	defer releaseStoreLock(lock)
	var rows []QueueRequestRecord
	for id := range plan {
		r, err := s.readRecord(id)
		if err != nil {
			return err
		}
		rows = append(rows, r)
	}
	return s.cancelProvenLocked(next, s.coveredRows(rows, plan), plan)
}
