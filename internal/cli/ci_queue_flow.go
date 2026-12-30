package cli

import (
	"slices"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

// Count events by their own timestamps. These are retained records, not
// a complete event stream. A claim is not a grant or a completed test.
type retainedFlow struct {
	Last      flowHour        `json:"last_hour"`
	Previous  flowHour        `json:"previous_hour"`
	Day       flowHour        `json:"last_24h"`
	HeavyLast flowHour        `json:"heavy_last_hour"`
	CPU       cpuObservations `json:"pending_cpu"`
}

type flowHour struct {
	Joined         int    `json:"joined"`
	Repeated       int    `json:"repeated"`
	Expired        int    `json:"expired"`
	OwnerCancelled int    `json:"owner_cancelled"`
	CPUHolds       int    `json:"cpu_hold_events"`
	PressureHolds  int    `json:"device_pressure_hold_events"`
	SwapHolds      int    `json:"swap_hold_events"`
	WorkerClaims   int    `json:"worker_claims"`
	Requested      int    `json:"requested"`
	FirstClaims    int    `json:"first_claims"`
	Passed         int    `json:"passed"`
	Failed         int    `json:"failed"`
	Superseded     int    `json:"superseded"`
	Cancelled      int    `json:"cancelled"`
	Skipped        int    `json:"skipped"`
	Unknown        int    `json:"unknown"`
	WaitSamples    int    `json:"first_claim_wait_samples"`
	P50            *int64 `json:"first_claim_wait_p50_ms"`
	P95            *int64 `json:"first_claim_wait_p95_ms"`
}

func retainedQueueFlow(records []cirun.QueueRequestRecord, now time.Time) retainedFlow {
	var flow retainedFlow
	flow.Last = flowWindow(records, now.Add(-time.Hour), now)
	flow.Previous = flowWindow(records, now.Add(-2*time.Hour), now.Add(-time.Hour))
	flow.Day = flowWindow(records, now.Add(-24*time.Hour), now)
	flow.HeavyLast = classFlowWindow(records, now.Add(-time.Hour), now, "heavy")
	flow.CPU = pendingCPU(records, now)
	return flow
}

func flowWindow(records []cirun.QueueRequestRecord, start, end time.Time) flowHour {
	return classFlowWindow(records, start, end, "")
}

func classFlowWindow(records []cirun.QueueRequestRecord, start, end time.Time, class string) flowHour {
	var out flowHour
	var waits []int64
	inside := func(at time.Time) bool { return !at.IsZero() && at.After(start) && !at.After(end) }
	for i := range records {
		r := &records[i]
		if class != "" && r.EffectiveEstimate().Class != class {
			continue
		}
		for _, sub := range r.Submissions {
			if !inside(sub.At) {
				continue
			}
			switch sub.Outcome {
			case "joined":
				out.Joined++
			case "repeated":
				out.Repeated++
			}
		}
		for _, attempt := range r.DrainAttempts {
			if attempt.Worker == nil && attempt.Mode == "" && inside(attempt.At) {
				switch attempt.PreclaimHold {
				case "cpu_load":
					out.CPUHolds++
				case "device_pressure":
					out.PressureHolds++
				case "swap":
					out.SwapHolds++
				}
			}
			if attempt.Worker != nil && inside(attempt.At) {
				out.WorkerClaims++
			}
		}
		if inside(r.RequestedAt) {
			out.Requested++
		}
		if inside(r.FirstClaimedAt) {
			out.FirstClaims++
			if !r.RequestedAt.IsZero() && !r.RequestedAt.After(r.FirstClaimedAt) {
				waits = append(waits, r.FirstClaimedAt.Sub(r.RequestedAt).Milliseconds())
			}
		}
		if inside(r.FinishedAt) {
			switch r.State {
			case cirun.RequestPass:
				out.Passed++
			case cirun.RequestFail:
				out.Failed++
			case cirun.RequestCancelled:
				out.Cancelled++
				switch r.Reason {
				case "expired":
					out.Expired++
				case "cancelled_by_owner":
					out.OwnerCancelled++
				}
				if r.Reason == "superseded" && r.SupersededBy != "" {
					out.Superseded++
				}
			case cirun.RequestSkipped:
				out.Skipped++
			case cirun.RequestUnknown:
				out.Unknown++
			}
		}
	}
	out.WaitSamples = len(waits)
	out.P50, out.P95 = flowPercentiles(waits)
	return out
}

func flowPercentiles(values []int64) (*int64, *int64) {
	n := len(values)
	if n == 0 {
		return nil, nil
	}
	slices.Sort(values)
	p50, p95 := values[(n*50+99)/100-1], values[(n*95+99)/100-1]
	return &p50, &p95
}

type cpuObservations struct {
	Requests int    `json:"requests"`
	Samples  int    `json:"span_samples"`
	P50      *int64 `json:"observed_span_p50_ms"`
	P95      *int64 `json:"observed_span_p95_ms"`
}

// One span per pending request. This is the distance between observed CPU
// decisions, including gaps, never an estimate of continuous blocked time.
func pendingCPU(records []cirun.QueueRequestRecord, now time.Time) cpuObservations {
	var spans []int64
	var out cpuObservations
	for i := range records {
		r := &records[i]
		if r.State != cirun.RequestPending || r.Attempts != 0 || !r.FirstClaimedAt.IsZero() || r.LeaseClaim != "" || !r.RetryQueuedAt.IsZero() {
			continue
		}
		var first, last time.Time
		valid := true
		seen := false
		for _, a := range r.DrainAttempts {
			if a.PreclaimHold != "cpu_load" || a.Worker != nil || a.Mode != "" {
				continue
			}
			seen = true
			start := a.At
			if a.Count > 1 {
				start = a.FirstAt
			}
			if start.IsZero() || start.Before(r.RequestedAt) || start.Before(last) || a.At.Before(start) || a.At.After(now) {
				valid = false
			}
			if first.IsZero() {
				first = start
			}
			last = a.At
		}
		if seen {
			out.Requests++
		}
		if valid && last.After(first) {
			spans = append(spans, last.Sub(first).Milliseconds())
		}
	}
	out.Samples = len(spans)
	out.P50, out.P95 = flowPercentiles(spans)
	return out
}
