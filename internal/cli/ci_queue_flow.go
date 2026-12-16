package cli

import (
	"slices"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

// Count events by their own timestamps. These are retained records, not
// a complete event stream. A claim is not a grant or a completed test.
type retainedFlow struct {
	Last     flowHour `json:"last_hour"`
	Previous flowHour `json:"previous_hour"`
}

type flowHour struct {
	Requested   int    `json:"requested"`
	FirstClaims int    `json:"first_claims"`
	Passed      int    `json:"passed"`
	Failed      int    `json:"failed"`
	Cancelled   int    `json:"cancelled"`
	Skipped     int    `json:"skipped"`
	Unknown     int    `json:"unknown"`
	WaitSamples int    `json:"first_claim_wait_samples"`
	P50         *int64 `json:"first_claim_wait_p50_ms"`
	P95         *int64 `json:"first_claim_wait_p95_ms"`
}

func retainedQueueFlow(records []cirun.QueueRequestRecord, now time.Time) retainedFlow {
	var hours [2]flowHour
	var waits [2][]int64
	window := func(at time.Time) int {
		if at.IsZero() || at.After(now) || !at.After(now.Add(-2*time.Hour)) {
			return -1
		}
		if at.After(now.Add(-time.Hour)) {
			return 0
		}
		return 1
	}
	for i := range records {
		r := &records[i]
		if j := window(r.RequestedAt); j >= 0 {
			hours[j].Requested++
		}
		if j := window(r.FirstClaimedAt); j >= 0 {
			hours[j].FirstClaims++
			if !r.RequestedAt.IsZero() && !r.RequestedAt.After(r.FirstClaimedAt) {
				waits[j] = append(waits[j], r.FirstClaimedAt.Sub(r.RequestedAt).Milliseconds())
			}
		}
		if j := window(r.FinishedAt); j >= 0 {
			switch r.State {
			case cirun.RequestPass:
				hours[j].Passed++
			case cirun.RequestFail:
				hours[j].Failed++
			case cirun.RequestCancelled:
				hours[j].Cancelled++
			case cirun.RequestSkipped:
				hours[j].Skipped++
			case cirun.RequestUnknown:
				hours[j].Unknown++
			}
		}
	}
	for j, values := range waits {
		n := len(values)
		if n > 0 {
			slices.Sort(values)
			hours[j].WaitSamples = n
			p50, p95 := values[(n*50+99)/100-1], values[(n*95+99)/100-1]
			hours[j].P50, hours[j].P95 = &p50, &p95
		}
	}
	return retainedFlow{Last: hours[0], Previous: hours[1]}
}
