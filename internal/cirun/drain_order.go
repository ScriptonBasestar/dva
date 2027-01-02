package cirun

import (
	"sort"
	"time"
)

// A repository that has just run yields to other repositories already
// waiting at completion. Rebuild from the same locked snapshot as the queue
// so the turn survives scheduler restarts without another state file.
func orderPending(records []QueueRequestRecord, cutoff time.Time) []QueueRequestRecord {
	return orderPendingAt(records, cutoff, time.Now())
}

// IdleQueuePosition observes base queue order using retained history. It does
// not predict host admission, exclusions or changes after the snapshot.
func IdleQueuePosition(records []QueueRequestRecord, id string, cutoff, now time.Time) (eligibleBefore int, eligible, found bool) {
	copyRecords := append([]QueueRequestRecord(nil), records...)
	for _, r := range orderPendingAt(copyRecords, cutoff, now) {
		if r.ID == id {
			return eligibleBefore, idleEligible(r, now), true
		}
		if idleEligible(r, now) {
			eligibleBefore++
		}
	}
	return 0, false, false
}

func orderPendingAt(records []QueueRequestRecord, cutoff, now time.Time) []QueueRequestRecord {
	served := make(map[string]time.Time)
	turns := newWeightedTurns()
	pending := records[:0]
	for _, r := range records {
		turns.observe(r, cutoff)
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
		ap, bp := queuePriorityAt(a, now), queuePriorityAt(b, now)
		if ap != bp {
			return ap > bp
		}
		at, bt := a.RetryQueuedAt, b.RetryQueuedAt
		if at.IsZero() {
			at = a.RequestedAt
			if !a.FirstQueuedAt.IsZero() {
				at = a.FirstQueuedAt
			}
		}
		if bt.IsZero() {
			bt = b.RequestedAt
			if !b.FirstQueuedAt.IsZero() {
				bt = b.FirstQueuedAt
			}
		}
		aTurn, bTurn := at, bt
		if last := served[a.CommonDir]; last.After(at) {
			aTurn = last
		}
		if last := served[b.CommonDir]; last.After(bt) {
			bTurn = last
		}
		// Apply the bounded head start after the repository turn. Otherwise
		// one recent service time masks every candidate's arrival time.
		aTurn = obligationTurn(aTurn, a, now)
		bTurn = obligationTurn(bTurn, b, now)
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
	turns.order(records, now)
	// Reserve the first heavy turn for the oldest overdue request. Leave
	// light positions intact. Admission, debounce and exclusions still apply.
	var oldestAt time.Time
	first, oldest := -1, -1
	for i := range records {
		r := &records[i]
		if r.EffectiveEstimate().Class != "heavy" || queuePriorityAt(*r, now) == 3 {
			continue
		}
		if first < 0 {
			first = i
		}
		start := r.turnStart()
		if !r.overdueAt(now) {
			continue
		}
		if oldest < 0 || start.Before(oldestAt) {
			oldest, oldestAt = i, start
		}
	}
	if oldest > first {
		for i := first; i < oldest; i++ {
			if records[i].EffectiveEstimate().Class == "heavy" {
				records[i], records[oldest] = records[oldest], records[i]
			}
		}
	}
	return records
}

func obligationTurn(turn time.Time, r QueueRequestRecord, now time.Time) time.Time {
	if (r.QueuePurpose != "user" && r.QueuePurpose != "required") || turn.IsZero() {
		return turn
	}
	since := r.FirstQueuedAt
	if since.IsZero() {
		since = r.RequestedAt
	}
	if !since.IsZero() && now.Sub(since) >= 30*time.Minute {
		return turn.Add(-30 * time.Minute)
	}
	return turn
}

// queuePriorityAt ages waiting requests while retaining repository fairness within a rank.
func queuePriorityAt(r QueueRequestRecord, now time.Time) int {
	if r.QueuePriority == "urgent" && r.PrioritySource != "profile" {
		return 3
	}
	return min(weightedRank(r, now), 2)
}

// A request aged beyond the high tier keeps its place outside the weighted
// rotation, but never acquires the privileges of a manual urgent request.
func weightedRank(r QueueRequestRecord, now time.Time) int {
	rank := 1
	switch r.QueuePriority {
	case "low":
		rank = 0
	case "high":
		rank = 2
	case "urgent":
		if r.PrioritySource != "profile" {
			return 3
		}
		rank = 2
	}
	since := r.FirstQueuedAt
	if since.IsZero() {
		since = r.RequestedAt
	}
	if !since.IsZero() && now.After(since) {
		rank += int(now.Sub(since) / (15 * time.Minute))
	}
	return rank
}

func queueDebounceUntil(r QueueRequestRecord) time.Time {
	if r.QueuePriority == "urgent" || r.Attempts > 0 || !r.RetryQueuedAt.IsZero() || r.QueueDebounce <= 0 || r.RequestedAt.IsZero() {
		return time.Time{}
	}
	until := r.RequestedAt.Add(r.QueueDebounce)
	first := r.FirstQueuedAt
	if first.IsZero() {
		first = r.RequestedAt
	}
	if r.QueueMaxWait > 0 {
		if limit := first.Add(r.QueueMaxWait); limit.Before(until) {
			until = limit
		}
	}
	return until
}

// ForecastOrder returns a snapshot of base drain order without mutating the
// caller's records. A running request occupies the queue before pending work.
func ForecastOrder(rows []QueueRequestRecord, now time.Time) []QueueRequestRecord {
	var ordered []QueueRequestRecord
	for i := range rows {
		if rows[i].State == RequestRunning {
			ordered = append(ordered, rows[i])
		}
	}
	return append(ordered, orderPendingAt(append([]QueueRequestRecord(nil), rows...), time.Time{}, now)...)
}
