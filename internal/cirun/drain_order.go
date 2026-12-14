package cirun

import (
	"sort"
	"time"
)

// A repository that has just run yields to other repositories already
// waiting at completion. Rebuild from the same locked snapshot as the queue
// so the turn survives scheduler restarts without another state file.
func orderPending(records []QueueRequestRecord, cutoff time.Time) []QueueRequestRecord {
	served := make(map[string]time.Time)
	pending := records[:0]
	for _, r := range records {
		if r.State == RequestPending {
			pending = append(pending, r)
		}
		if r.CommonDir == "" || r.Attempts == 0 {
			continue
		}
		last := r.RetryQueuedAt
		if !r.Live() {
			if r.FinishedAt.Before(cutoff) {
				continue
			}
			if (r.State == RequestPass || r.State == RequestFail || r.State == RequestUnknown) && r.Reason != ReasonJoined {
				last = r.FinishedAt
			}
		}
		if last.After(served[r.CommonDir]) {
			served[r.CommonDir] = last
		}
	}
	records = pending
	sort.SliceStable(records, func(i, j int) bool {
		a, b := records[i], records[j]
		at, bt := a.RetryQueuedAt, b.RetryQueuedAt
		if at.IsZero() {
			at = a.RequestedAt
		}
		if bt.IsZero() {
			bt = b.RequestedAt
		}
		aTurn, bTurn := at, bt
		if last := served[a.CommonDir]; last.After(at) {
			aTurn = last
		}
		if last := served[b.CommonDir]; last.After(bt) {
			bTurn = last
		}
		if !aTurn.Equal(bTurn) {
			return aTurn.Before(bTurn)
		}
		if !at.Equal(bt) {
			return at.Before(bt)
		}
		if !a.RequestedAt.Equal(b.RequestedAt) {
			return a.RequestedAt.Before(b.RequestedAt)
		}
		return a.ID < b.ID
	})
	return records
}
