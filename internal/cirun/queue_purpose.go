package cirun

import (
	"errors"
	"regexp"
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
		return errors.New("--queue-series requires --queue-purpose optional, --head and a feedback profile with queue_supersede_pending: true, without fresh or rerun")
	}
	return nil
}

func (r QueueRequestRecord) replacementEnabled() bool {
	if r.QueueSeries != "" {
		return r.QueuePurpose == "optional" && seriesName.MatchString(r.QueueSeries) && r.SupersedeBranch == ""
	}
	return !r.protected() && r.SupersedeBranch != ""
}

func (r QueueRequestRecord) sameReplacementScope(next QueueRequestRecord) bool {
	if !r.replacementEnabled() || !next.replacementEnabled() || r.QueueSeries != next.QueueSeries {
		return false
	}
	a, b := r.reviewScope(), next.reviewScope()
	if r.QueueSeries != "" {
		// An explicit series spans worktrees in one Git common directory.
		a.top, b.top = "", ""
	}
	return r.SupersedeBranch == next.SupersedeBranch && a == b
}
