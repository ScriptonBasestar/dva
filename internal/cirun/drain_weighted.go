package cirun

import "time"

// Each slot remembers the last time it was served. The least recently
// served slot wins, with higher priority breaking ties. No scheduler-local
// cursor is needed, and absent tiers give up their share immediately.
type weightedTurns [3][]time.Time

func newWeightedTurns() weightedTurns {
	return weightedTurns{make([]time.Time, 1), make([]time.Time, 2), make([]time.Time, 4)}
}

// Keep the most recent service times in ascending order even when the
// request store is scanned out of order.
func (t weightedTurns) record(rank int, at time.Time) {
	slots := t[rank]
	if at.After(slots[0]) {
		i := 0
		for i+1 < len(slots) && at.After(slots[i+1]) {
			slots[i] = slots[i+1]
			i++
		}
		slots[i] = at
	}
}

func (t weightedTurns) observe(r QueueRequestRecord, cutoff time.Time) {
	// Joining on retry does not erase the original counted attempt.
	if !r.WeightedTurns || (r.Attempts == 0 && r.State != RequestRunning) {
		return
	}
	at := r.FirstClaimedAt
	if at.IsZero() || at.Before(cutoff) {
		return
	}
	if rank := queuePriorityAt(r, at); rank < len(t) {
		t.record(rank, at)
	}
}

// Only permute opted-in slots. Preserve strict and urgent positions, and
// retain the existing repository and obligation order within each tier.
func (t weightedTurns) order(records []QueueRequestRecord, now time.Time) {
	var tiers [3][]int
	var positions []int
	for i, r := range records {
		if r.WeightedTurns {
			if rank := queuePriorityAt(r, now); rank < len(t) {
				tiers[rank] = append(tiers[rank], i)
				positions = append(positions, i)
			}
		}
	}
	if len(positions) < 2 {
		return
	}
	ordered := make([]QueueRequestRecord, 0, len(positions))
	for i := range positions {
		best := -1
		for rank, tier := range tiers {
			if len(tier) > 0 && (best < 0 || !t[rank][0].After(t[best][0])) {
				best = rank
			}
		}
		ordered = append(ordered, records[tiers[best][0]])
		tiers[best] = tiers[best][1:]
		t.record(best, now.Add(time.Duration(i+1)))
	}
	for i, pos := range positions {
		records[pos] = ordered[i]
	}
}
