package cli

import (
	"fmt"
	"os"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

// A snapshot for planning optional feedback only. No scheduling decision or
// execution evidence depends on this model. Treat terminal cancellations and
// skips as bookkeeping, not worker throughput.
type queueForecast struct {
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
	f := queueForecast{Method: "retained_pass_fail_24h_no_arrivals", Classes: map[string]*forecastClass{"heavy": {}, "light": {}},
		OptionalLimit: cirun.HostOptionalHeavyLimit, Action: "check_existing_first"}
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
		}
	}
	// Use class-specific rates measured over the same wall-clock window.
	// A cold class with live work makes the aggregate unknown.
	var longest int64
	known := true
	for name, c := range f.Classes {
		live := c.Pending + c.Running
		if live == 0 {
			c.WaitSeconds = new(int64)
			continue
		}
		if name == "unknown" || c.Results < 3 {
			known = false
			continue
		}
		seconds := (int64(live)*86400 + int64(c.Results) - 1) / int64(c.Results)
		c.WaitSeconds = &seconds
		longest = max(longest, seconds)
	}
	if known {
		f.ClearSeconds = &longest
	}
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
