package cirun

import (
	"context"
	"reflect"
	"slices"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// Only an inherited obligation can make a direct cancellation discoverable.
// A verified incoming link also suffices when following an older key.
func (r QueueRequestRecord) HasSuccessorLookup() bool {
	return r.State == RequestCancelled && (r.Reason == "superseded" || r.CoverageBaseBound && r.cancelledTarget())
}

func (r QueueRequestRecord) cancelledTarget() bool {
	return r.State == RequestCancelled && r.Reason == "cancelled_by_owner" && r.SupersededBy == "" &&
		r.Attempts == 0 && r.LiveJoins != nil && *r.LiveJoins == 0 && r.QueuePolicy == "latest-pending" &&
		r.needsBoundReceipt() && replayIntent(r) && r.targetGroup() && strings.HasPrefix(r.SupersedeBranch, queueTargetRemote)
}

type reconnectMatch struct {
	record  QueueRequestRecord
	binding string
	proof   replayEvidence
	steps   []config.CIStep
}

func reconnectScope(a, b QueueRequestRecord) bool {
	if !a.RequestedAt.Before(b.RequestedAt) || !localReplayInputs(b) || !equalEnvStates(a.EnvFiles, b.EnvFiles) {
		return false
	}
	x, y := a.exactReviewScope(), b.exactReviewScope()
	x.top, y.top, x.profile, y.profile = "", "", "", ""
	if x != y {
		return false
	}
	if b.QueuePurpose == "user" && b.QueuePolicy == "all" {
		return true
	}
	return integratedScope(a, b) && b.targetGroup() && a.SupersedeBranch == b.SupersedeBranch
}

// Read-only evidence discovery. Pinned user runs remain protected from
// replacement. Never select by outcome or fall back after a bad receipt.
func (s RequestStore) reconnect(ctx context.Context, a QueueRequestRecord, expected replayEvidence) (reconnectMatch, bool) {
	src, from, ok := checkedProfile(a, queuedConfig(ctx, a))
	if !ok || expected.Profile != "" && from != expected {
		return reconnectMatch{}, false
	}
	rows, err := s.List(true)
	if err != nil {
		return reconnectMatch{}, false
	}
	for _, b := range slices.Backward(rows) {
		if ctx.Err() != nil {
			break
		}
		if b.State != RequestPending && b.State != RequestRunning && b.State != RequestPass && b.State != RequestFail || !reconnectScope(a, b) {
			continue
		}
		c := queuedConfig(ctx, b)
		dst, to, ok := evidenceProfile(b, c)
		if !ok || from.Contract != to.Contract || !coversChecks(src, dst) {
			continue
		}
		ref := a.SupersedeBranch
		if b.QueuePurpose == "user" {
			name := c.CI.QueueTarget
			if name == "" {
				name = inferredQueueTarget(ctx, b, nil)
			}
			if name == "" || queueTargetRemote+name != ref {
				continue
			}
		}
		if targetContains(ctx, b, ref) != "" || integratedWitness(ctx, a, b) == "" {
			continue
		}
		current, key, err := s.GetBound(b.ID)
		if err != nil || !reflect.DeepEqual(current, b) || ctx.Err() != nil {
			break
		}
		return reconnectMatch{b, key, to, dst.Steps}, true
	}
	return reconnectMatch{}, false
}
