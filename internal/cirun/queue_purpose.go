package cirun

import (
	"errors"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// QueueIntent describes the original submission, not the execution identity.
// Joined requests retain their own verification obligation via LiveJoins.
type QueueIntent struct {
	QueuePurpose string `json:"queue_purpose,omitempty"`
	QueueSeries  string `json:"queue_series,omitempty"`
}

var seriesName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

func (q QueueIntent) protected() bool {
	return q.QueuePurpose != "" && q.QueuePurpose != "optional"
}

func (q QueueIntent) validate(pinned, retry, fresh, enabled bool) error {
	switch q.QueuePurpose {
	case "", "optional", "required", "user":
	default:
		return errors.New("--queue-purpose must be optional, required or user")
	}
	if q.QueueSeries == "" {
		return nil
	}
	if !seriesName.MatchString(q.QueueSeries) {
		return errors.New("--queue-series requires a 1-64 character ASCII identifier starting with a letter or digit, then letters, digits, dots, underscores or hyphens")
	}
	if q.QueuePurpose != "optional" || !pinned || retry || fresh || !enabled {
		return errors.New("--queue-series requires --queue-purpose optional, --head and queue_allow_series: true or a feedback profile with queue_supersede_pending: true, without fresh or rerun")
	}
	return nil
}

// A successful successor needs a receipt bound to the queued profile.
func (r QueueRequestRecord) needsBoundReceipt() bool {
	return (r.QueuePurpose == "user" && len(r.RequiredProfile) == 64) || r.transferableRequired() || (r.QueuePurpose == "required" && r.RequiredProfile != "" && r.QueuePolicy == "") || (r.QueuePurpose == "optional" && r.RequiredProfile != "" && r.QueuePolicy == "latest-pending")
}

// Required records predating explicit transfer consent remain pinned.
func (r QueueRequestRecord) transferableRequired() bool {
	return r.QueuePurpose == "required" && r.QueuePolicy == "latest-pending" &&
		len(r.RequiredProfile) == 64 && r.QueueSeries == "" && !r.Fresh &&
		r.Executor == "" && r.FederationScope == ""
}

func (r QueueRequestRecord) replaceablePurpose() bool {
	return r.QueuePurpose == "optional" || r.transferableRequired()
}

func (r QueueRequestRecord) replacementEnabled() bool {
	if r.QueueSeries != "" {
		return r.QueuePurpose == "optional" && seriesName.MatchString(r.QueueSeries) && r.SupersedeBranch == ""
	}
	return (!r.protected() || r.transferableRequired()) && r.SupersedeBranch != ""
}

// ReplacementRetentionReason reports request-local facts only. A matching
// replacement and the locked recheck remain necessary.
func (r QueueRequestRecord) ReplacementRetentionReason() string {
	if r.State != RequestPending {
		return ""
	}
	if r.protected() && !r.transferableRequired() {
		return "protected_purpose"
	}
	if r.LiveJoins == nil {
		return "join_history_unknown"
	}
	if *r.LiveJoins != 0 {
		return "joined_request"
	}
	if !r.replacementEnabled() {
		return "replacement_not_enabled"
	}
	if r.UID != os.Getuid() {
		return "different_owner"
	}
	if !r.replaceableHistory() {
		return "execution_or_hold_history"
	}
	return "requires_pair_verification"
}

const (
	holdCPULoad  = "cpu_load"
	holdSwap     = "swap"
	holdPressure = "device_pressure"
)

// Only replacement can discount the exact historical swap and memory
// warnings. Pruning and expiration require typed resource holds.
func (r QueueRequestRecord) replaceableHistory() bool {
	latest := r.QueuePolicy == "latest-pending" || r.QueuePolicy == "latest-only"
	series := r.QueuePolicy == "" && r.QueueSeries != "" && r.replacementEnabled()
	if r.replaceablePurpose() && (latest || series) {
		// This scheduler hold is before claiming. Keep all other history and
		// run the usual ownership, claim and join checks on an isolated copy.
		attempts := make([]DrainAttempt, 0, len(r.DrainAttempts))
		for _, a := range r.DrainAttempts {
			yield := latest && a.Reason == reasonYieldFit && a.PreclaimHold == ""
			legacy := a.PreclaimHold == "" && (a.Reason == "heavy device pressure: memory pressure warning" || legacySwapCeiling(a.Reason))
			if a.Worker == nil && a.Mode == "" && (yield || resourcePreclaimHold(a.PreclaimHold) || legacy) {
				continue
			}
			attempts = append(attempts, a)
		}
		copy := r
		copy.DrainAttempts = attempts
		return copy.unjoinedBeforeClaim()
	}
	return r.unjoinedBeforeClaim() && (len(r.DrainAttempts) == 0 || r.QueuePurpose == "optional")
}

func resourcePreclaimHold(hold string) bool {
	switch hold {
	case holdCPULoad, holdSwap, holdPressure:
		return true
	default:
		return false
	}
}

// Older swap ceilings stored only the Gate sentence. Accept that decimal
// sentence alone, never a prefix or other load prose.
func legacySwapCeiling(reason string) bool {
	body, ok := strings.CutPrefix(reason, "swap used ")
	if !ok {
		return false
	}
	used, limit, ok := strings.Cut(body, " bytes is not below ")
	if !ok {
		return false
	}
	// Gate compares signed byte counts against a positive ceiling.
	u, errUsed := strconv.ParseInt(used, 10, 64)
	l, errLimit := strconv.ParseInt(limit, 10, 64)
	return errUsed == nil && errLimit == nil && l > 0 && u >= l &&
		strconv.FormatInt(u, 10) == used && strconv.FormatInt(l, 10) == limit
}

func (r QueueRequestRecord) sameReplacementScope(next QueueRequestRecord) bool {
	if r.Executor != next.Executor || r.FederationScope != next.FederationScope || !r.replacementEnabled() || !next.replacementEnabled() || r.QueueSeries != next.QueueSeries {
		return false
	}
	// A covered predecessor must remain resolvable through every
	// subsequent link, including the final profile and receipt.
	if r.CoverageBaseBound {
		// A repeated submission has no ID or timestamp until recorded.
		// Check its intent on a copy without relaxing stored record checks.
		if next.ID == "" && next.RequestedAt.IsZero() {
			next.RequestedAt = r.RequestedAt
		}
		if !replayIntent(next) || !next.needsBoundReceipt() || !next.targetGroup() {
			return false
		}
	}
	// Older optional records without a fingerprint retain their existing scope.
	// A replay can bind both the original base and the exact profile. Even
	// previously migrated records must keep that binding after inheritance.
	if r.QueuePurpose == "optional" && r.RequiredProfile != "" {
		if r.RequiredContract != next.RequiredContract {
			return false
		}
		if r.MigratedProfile != "" && !r.FirstQueuedAt.IsZero() && r.Base != next.Base {
			return false
		}
		if r.RequiredProfile != next.RequiredProfile &&
			(!r.FirstQueuedAt.IsZero() || !independentBases(r, next) ||
				len(r.MigratedProfile) != 64 || r.MigratedProfile != next.RequiredProfile) {
			return false
		}
	}
	if r.transferableRequired() || next.transferableRequired() {
		if !r.transferableRequired() || !next.transferableRequired() || r.RequiredProfile != next.RequiredProfile ||
			r.RequiredContract != next.RequiredContract || r.PendingTarget != next.PendingTarget {
			return false
		}
	}
	if len(r.DrainAttempts) != 0 && !next.replaceablePurpose() {
		return false
	}
	a, b := r.exactReviewScope(), next.exactReviewScope()
	if independentBases(r, next) {
		a.base, b.base = "", ""
	}
	if r.QueueSeries != "" || r.targetGroup() {
		// A series and a target branch span worktrees in one Git common directory.
		a.top, b.top = "", ""
	}
	return r.SupersedeBranch == next.SupersedeBranch && a == b
}
