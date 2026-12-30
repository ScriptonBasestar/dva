package cirun

import "time"

// QueuePressure is sampled by the regular drain and by queue summary. Counts
// describe retained records only. A cancellation is an exit, not a test pass.
type QueuePressure struct {
	ObservedAt    time.Time `json:"observed_at"`
	Pending       int       `json:"pending"`
	OldestSeconds int64     `json:"oldest_seconds"`
	Over24h       int       `json:"waiting_24h"`
	UnknownAge    int       `json:"unknown_age"`
	Requested     int       `json:"requested_24h"`
	Finished      int       `json:"finished_24h"`
	Net           int       `json:"net_24h"`
	GrowthHours   int       `json:"consecutive_growth_hours"`
	Warnings      []string  `json:"warnings,omitempty"`
}

func ObserveQueuePressure(rows []QueueRequestRecord, now time.Time) *QueuePressure {
	p := &QueuePressure{ObservedAt: now}
	var delta [24]int
	for i := range rows {
		r := &rows[i]
		if r.State == RequestPending {
			p.Pending++
			start := r.RequestedAt
			if !r.FirstQueuedAt.IsZero() && r.FirstQueuedAt.Before(start) {
				start = r.FirstQueuedAt
			}
			if start.IsZero() || start.After(now) {
				p.UnknownAge++
			} else {
				age := now.Sub(start)
				p.OldestSeconds = max(p.OldestSeconds, int64(age/time.Second))
				if age >= 24*time.Hour {
					p.Over24h++
				}
			}
		}
		for j, at := range [...]time.Time{r.RequestedAt, r.FinishedAt} {
			age := now.Sub(at)
			if at.IsZero() || age < 0 || age > 24*time.Hour {
				continue
			}
			h := min(int(age/time.Hour), 23)
			if j == 0 {
				p.Requested++
				delta[h]++
			} else {
				p.Finished++
				delta[h]--
			}
		}
	}
	p.Net = p.Requested - p.Finished
	for _, n := range delta {
		if n <= 0 {
			break
		}
		p.GrowthHours++
	}
	if p.Over24h > 0 {
		p.Warnings = append(p.Warnings, "waiting_24h")
	}
	if p.Pending > 0 && p.GrowthHours >= 2 {
		p.Warnings = append(p.Warnings, "sustained_growth")
	}
	return p
}
