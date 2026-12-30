package cli

import (
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// A snapshot for planning optional feedback only. No scheduling decision or
// execution evidence depends on this model. Treat terminal cancellations and
// skips as bookkeeping, not worker throughput.
type queueForecast struct {
	Requests      []requestForecast         `json:"requests,omitempty"`
	Method        string                    `json:"method"`
	Classes       map[string]*forecastClass `json:"classes"`
	ClearSeconds  *int64                    `json:"clear_seconds"`
	OptionalHeavy int                       `json:"pending_optional_heavy"`
	OptionalLimit int                       `json:"optional_heavy_limit"`
	Action        string                    `json:"optional_action"`
}

type forecastClass struct {
	Pending     int    `json:"pending"`
	Running     int    `json:"running"`
	Results     int    `json:"results_24h"`
	WaitSeconds *int64 `json:"tail_wait_seconds"`
}

func queueForecastFor(rows []cirun.QueueRequestRecord, now time.Time) queueForecast {
	return forecastWithPolicy(rows, now, resourceadmission.Policy{})
}

func forecastWithPolicy(rows []cirun.QueueRequestRecord, now time.Time, policy resourceadmission.Policy) queueForecast {
	f := queueForecast{Method: "profile_duration_serial_no_arrivals", Classes: map[string]*forecastClass{"heavy": {}, "light": {}},
		OptionalLimit: cirun.HostOptionalHeavyLimit, Action: "check_existing_first"}
	history := map[durationKey][]int64{}
	cutoff := now.Add(-24 * time.Hour)
	for i := range rows {
		r := &rows[i]
		class := r.EffectiveEstimate().Class
		if class != "heavy" && class != "light" {
			class = "unknown"
		}
		c := f.Classes[class]
		if c == nil {
			c = &forecastClass{}
			f.Classes[class] = c
		}
		switch r.State {
		case cirun.RequestRunning:
			c.Running++
		case cirun.RequestPending:
			c.Pending++
			if class == "heavy" && r.QueuePurpose == "optional" && r.UID == os.Getuid() && r.CommonDir != "" && r.FederationScope == "" && r.Executor == "" {
				f.OptionalHeavy++
			}
		case cirun.RequestPass, cirun.RequestFail:
			if r.FinishedAt.After(cutoff) && !r.FinishedAt.After(now) {
				c.Results++
			}
			claim := lastClaim(r)
			if r.Reason != cirun.ReasonJoined && !claim.IsZero() && r.FinishedAt.After(claim) && !r.FinishedAt.After(now) && r.Attempts <= 1 && r.RetryQueuedAt.IsZero() {
				k := durationGroup(*r)
				history[k] = append(history[k], int64((r.FinishedAt.Sub(claim)-1)/time.Second)+1)
			}
		}
	}
	for _, v := range history {
		slices.Sort(v)
	}
	cursor := new(int64)
	ordered := cirun.ForecastOrder(rows, now)
	var pairEnd *int64
	paired := false
	for i, r := range ordered {
		start := cursor
		if r.State == cirun.RequestRunning {
			start = new(int64)
		}
		if !paired && i+1 < len(ordered) {
			tail := ordered[i+1:]
			if offset := cirun.ForecastCompanion(policy, r, tail, now); offset >= 0 {
				chosen := tail[offset]
				copy(tail[1:offset+1], tail[:offset])
				tail[0] = chosen
				f.Method = "profile_duration_parallel_no_arrivals"
				paired = true
			}
		}

		k := durationGroup(r)
		c := f.Classes[k.class]
		if c == nil {
			c = f.Classes["unknown"]
		}
		v := history[k]
		item := requestForecast{ID: r.ID, Profile: r.Profile, Class: k.class, Samples: len(v), Confidence: "insufficient", Start: start}
		if r.State == cirun.RequestRunning {
			item.Start = nil
		}
		if len(v) >= 3 && k.repo != "" && k.profile != "" && (k.class == "heavy" || k.class == "light") {
			median, high := v[(len(v)-1)/2], v[(9*len(v)-1)/10]
			item.Median, item.P90 = &median, &high
			item.Confidence = "low"
			if len(v) >= 10 {
				item.Confidence = "moderate"
			}
			left := median
			if r.State == cirun.RequestRunning {
				claim := lastClaim(&r)
				elapsed := int64(now.Sub(claim) / time.Second)
				if claim.IsZero() || claim.After(now) || r.Attempts > 0 || elapsed >= high {
					left = 0
					item.Confidence = "unknown_remaining"
				} else if elapsed >= median {
					left = high - elapsed
					item.Confidence = "low"
				} else {
					left -= elapsed
				}
			}
			if left > 0 {
				item.Remaining = &left
				if start != nil {
					finish := *start + left
					item.Finish = &finish
				}
			}
		}
		c.WaitSeconds = item.Finish
		switch {
		case r.State == cirun.RequestRunning:
			if i > 0 {
				f.Method = "profile_duration_parallel_no_arrivals"
			}
			cursor = laterFinish(cursor, item.Finish)
		case paired && k.class == "heavy":
			pairEnd = item.Finish
		case paired:
			cursor = laterFinish(pairEnd, item.Finish)
			paired = false
		default:
			cursor = item.Finish
		}
		f.Requests = append(f.Requests, item)
	}
	for _, c := range f.Classes {
		if c.Pending+c.Running == 0 {
			c.WaitSeconds = new(int64)
		}
	}
	f.ClearSeconds = cursor
	if f.OptionalHeavy*5 >= f.OptionalLimit*4 || f.Classes["heavy"].Pending >= f.OptionalLimit {
		f.Action = "consolidate_before_submitting"
	}
	return f
}

func forecastDuration(seconds *int64) string {
	if seconds == nil {
		return "unknown"
	}
	return fmt.Sprintf("%ds", *seconds)
}

type durationKey struct{ repo, dir, profile, class string }

func durationGroup(r cirun.QueueRequestRecord) durationKey {
	return durationKey{r.CommonDir, r.RelPath, r.Profile, r.EffectiveEstimate().Class}
}

type requestForecast struct {
	ID         string `json:"request_id"`
	Profile    string `json:"profile"`
	Class      string `json:"class"`
	Samples    int    `json:"samples"`
	Confidence string `json:"confidence"`
	Median     *int64 `json:"median_seconds"`
	P90        *int64 `json:"p90_seconds"`
	Remaining  *int64 `json:"remaining_seconds"`
	Start      *int64 `json:"start_in_seconds"`
	Finish     *int64 `json:"finish_in_seconds"`
}

func laterFinish(a, b *int64) *int64 {
	if a == nil || b == nil {
		return nil
	}
	if *a > *b {
		return a
	}
	return b
}

// A post-claim refusal can requeue work without incrementing Attempts.
// Only the last running decision starts the final occupancy interval.
func lastClaim(r *cirun.QueueRequestRecord) time.Time {
	for _, a := range slices.Backward(r.DrainAttempts) {
		if a.Reason == cirun.RequestRunning {
			return a.At
		}
	}
	if len(r.DrainAttempts) == 0 {
		return r.FirstClaimedAt
	}
	return time.Time{}
}
