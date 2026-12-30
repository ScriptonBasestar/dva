package cirun

import (
	"fmt"
	"os"
	"strings"
	"time"
)

const (
	focusHoldReason   = "heavy work is held in the focus window"
	holdFocus         = "focus"
	holdFocusBoundary = "focus_boundary"
)

// Older gates emitted prose. Accept only the canonical duration and timestamp
// emitted by Schedule.Gate, never the generic watchdog reason or a prefix alone.
func legacyFocusBoundary(reason string) bool {
	body, ok := strings.CutPrefix(reason, "now + effective limit ")
	if !ok {
		return false
	}
	limit, stamp, ok := strings.Cut(body, " reaches the focus window at ")
	if !ok {
		return false
	}
	d, err := time.ParseDuration(limit)
	if err != nil || d <= 0 || d.String() != limit {
		return false
	}
	const layout = "2006-01-02 15:04 MST"
	at, err := time.Parse(layout, stamp)
	return err == nil && at.Format(layout) == stamp
}

func (a DrainAttempt) beforeFocusClaim() bool {
	if a.Worker != nil || a.Mode != "" {
		return false
	}
	switch a.PreclaimHold {
	case holdFocus, holdFocusBoundary, "debounce":
		return true
	case "":
		return a.Reason == focusHoldReason || legacyFocusBoundary(a.Reason)
	default:
		return false
	}
}

func (r QueueRequestRecord) retentionReason() string {
	// Only local, explicitly optional feedback may discount typed resource
	// holds for expiry or owner-reviewed pruning. Replacement has its own rules.
	localFeedback := r.QueuePurpose == "optional" && r.QueuePolicy != "all" &&
		r.Executor == "" && r.FederationScope == ""
	return r.historyBlocker(localFeedback)
}

func (r QueueRequestRecord) historyBlocker(allowResourceHolds bool) string {
	switch {
	case r.LiveJoins == nil:
		return "join_history_unknown"
	case *r.LiveJoins != 0:
		return "joined_request"
	case r.Fresh:
		return "fresh"
	case r.State != RequestPending || !r.FirstClaimedAt.IsZero() || r.LeaseClaim != "":
		return "claimed_or_running"
	case r.Attempts != 0 || !r.RetryQueuedAt.IsZero():
		return "attempted_or_retry"
	case r.RequestedAt.IsZero():
		return "missing_request_time"
	}
	for _, attempt := range r.DrainAttempts {
		if allowResourceHolds && attempt.Worker == nil && attempt.Mode == "" && resourcePreclaimHold(attempt.PreclaimHold) {
			continue
		}
		if !attempt.beforeFocusClaim() {
			return "other_drain_history"
		}
	}
	return ""
}

func (r QueueRequestRecord) unjoinedBeforeClaim() bool {
	return r.historyBlocker(false) == ""
}

// Keep the default derived: replay and coverage distinguish an explicit
// expiry from a successor that acquires an obligation under the store lock.
func (r QueueRequestRecord) expirationDeadline() (time.Time, error) {
	if r.protected() || r.UID != os.Getuid() || r.retentionReason() != "" {
		return time.Time{}, nil
	}
	if r.QueueExpireAfter != "" {
		duration, err := time.ParseDuration(r.QueueExpireAfter)
		if err != nil || duration <= 0 || duration > 30*24*time.Hour {
			return time.Time{}, storeError(fmt.Errorf("request %s: invalid queue_expire_after", r.ID))
		}
		return r.RequestedAt.Add(duration), nil
	}
	if r.QueuePurpose != "optional" || r.QueuePolicy != "latest-pending" || !r.replacementEnabled() ||
		r.QueueSeries != "" || r.Executor != "" || r.FederationScope != "" || r.InterruptBy != "" ||
		r.CoverageBaseBound || !r.FirstQueuedAt.IsZero() {
		return time.Time{}, nil
	}
	return r.RequestedAt.Add(48 * time.Hour), nil
}

// drainSnapshot expires eligible requests and returns the resulting records
// from one locked read. Include terminal records for repository turn ordering.
// Claims still recheck state under the store lock before starting work.
func (s RequestStore) drainSnapshot(now time.Time) ([]QueueRequestRecord, error) {
	lock, err := s.lock(true)
	if err != nil {
		return nil, err
	}
	defer releaseStoreLock(lock)
	records, err := s.readAll()
	if err != nil {
		return nil, err
	}
	for i, r := range records {
		deadline, err := r.expirationDeadline()
		if err != nil {
			return nil, err
		}
		if deadline.IsZero() || now.Before(deadline) {
			continue
		}
		r.State, r.Reason = RequestCancelled, "expired"
		r.CancelDetail = "pending feedback request exceeded queue_expire_after"
		if r.QueueExpireAfter == "" {
			r.CancelDetail = "optional pending request exceeded default lifetime (48h)"
		}
		r.FinishedAt = now.UTC()
		if err := s.writeRecord(r); err != nil {
			return nil, err
		}
		records[i] = r
	}
	return records, nil
}
