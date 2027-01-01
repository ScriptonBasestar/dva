package cirun

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ResourceCost is advisory receipt telemetry, never an admission request.
type ResourceCost struct {
	Version  int  `json:"version"`
	Points   int  `json:"points"`
	Measured bool `json:"measured"`
}

func scoreCost(cores, mib float64, elapsed time.Duration, measured bool) *ResourceCost {
	s := elapsed.Seconds()
	v := 50*cores/(cores+1) + 30*mib/(mib+1024) + 20*s/(s+180)
	if !measured {
		v += 10
	}
	return &ResourceCost{1, min(100, max(10, int(math.Round(v)))), measured}
}

func observedCost(r Report) *ResourceCost {
	if r.Duration <= 0 {
		return nil
	}
	var cpu, peak float64
	for _, step := range r.Steps {
		if step.Status == "skipped" {
			continue
		}
		u := step.OSWaitResources
		if u == nil || u.CollectionStatus != "available" || u.PeakRSSBytes == nil || *u.PeakRSSBytes <= 0 {
			return scoreCost(1, 1024, r.Duration, false)
		}
		user, e1 := time.ParseDuration(u.UserCPU)
		sys, e2 := time.ParseDuration(u.SystemCPU)
		if e1 != nil || e2 != nil || user < 0 || sys < 0 {
			return scoreCost(1, 1024, r.Duration, false)
		}
		cpu += user.Seconds() + sys.Seconds()
		peak = max(peak, float64(*u.PeakRSSBytes)/(1<<20))
	}
	if peak == 0 {
		return scoreCost(1, 1024, r.Duration, false)
	}
	return scoreCost(cpu/r.Duration.Seconds(), peak, r.Duration, true)
}

type ShadowRow struct {
	ID       string        `json:"request_id"`
	Class    string        `json:"actual_class"`
	Estimate ResourceCost  `json:"predicted_cost"`
	Samples  int           `json:"samples"`
	Observed *ResourceCost `json:"observed_cost,omitempty"`
	ActualMS int64         `json:"actual_wait_ms"`
	ShadowMS int64         `json:"shadow_wait_ms"`
}
type ShadowReport struct {
	Schema     string      `json:"schema"`
	Slots      int         `json:"slots"`
	Budget     int         `json:"budget"`
	Excluded   int         `json:"excluded"`
	Missing    int         `json:"unverified_receipts"`
	ActualMean float64     `json:"actual_mean_ms"`
	ShadowMean float64     `json:"shadow_mean_ms"`
	ActualP95  int64       `json:"actual_p95_ms"`
	ShadowP95  int64       `json:"shadow_p95_ms"`
	Earlier    int         `json:"earlier"`
	Later      int         `json:"later"`
	Rows       []ShadowRow `json:"requests"`
}

type shadowKey struct {
	repo, dir, sub, profile string
	fresh                   bool
}
type shadowJob struct {
	key                 shadowKey
	arrival, start, end time.Time
	success             bool
	limit               time.Duration
	row                 ShadowRow
}

// QueueShadow releases the store lock before reading immutable receipt snapshots.
// Ignore unbound measurements and never follow a receipt outside the CI store.
func (s RequestStore) QueueShadow(ctx context.Context) (ShadowReport, error) {
	records, err := s.List(true)
	if err != nil {
		return ShadowReport{}, err
	}
	var jobs []*shadowJob
	dir := filepath.Join(filepath.Dir(s.Dir), "ci")
	missing := 0
	for i := range records {
		if err := ctx.Err(); err != nil {
			return ShadowReport{}, err
		}
		r := records[i]
		if !eligibleResult(r) || r.UID != os.Getuid() || r.CommonDir == "" || r.Executor != "" || r.FederationScope != "" || r.Attempts != 1 || !r.RetryQueuedAt.IsZero() || r.RequestedAt.IsZero() || r.FirstClaimedAt.Before(r.RequestedAt) || !r.FinishedAt.After(r.FirstClaimedAt) {
			continue
		}
		report, e := readResultReceipt(dir, r.Receipt)
		if e != nil || !matchesResult(r, report) {
			missing++
			continue
		}
		limit, _ := time.ParseDuration(r.Estimate.Timeout)
		j := &shadowJob{key: shadowKey{r.CommonDir, r.RelPath, r.Subproject, r.Profile, r.Fresh}, arrival: r.RequestedAt, start: r.FirstClaimedAt, end: r.FinishedAt, success: r.State == RequestPass, limit: limit}
		j.row = ShadowRow{ID: r.ID, Class: r.EffectiveEstimate().Class, Observed: observedCost(report), ActualMS: j.start.Sub(j.arrival).Milliseconds()}
		jobs = append(jobs, j)
	}
	result, err := replayShadow(ctx, jobs)
	result.Excluded = len(records) - len(jobs)
	result.Missing = missing
	return result, err
}

// Only successes already finished at submission can predict this request.
// Keep the most recent eight observations per checkout and invocation.
func predictShadow(jobs []*shadowJob) {
	finished := slices.Clone(jobs)
	slices.SortStableFunc(finished, func(a, b *shadowJob) int { return a.end.Compare(b.end) })
	history := map[shadowKey][]*shadowJob{}
	for _, j := range jobs {
		for len(finished) > 0 && !finished[0].end.After(j.arrival) {
			p := finished[0]
			finished = finished[1:]
			if p.success && p.row.Observed != nil && p.row.Observed.Measured {
				a := append(history[p.key], p)
				history[p.key] = a[max(0, len(a)-8):]
			}
		}
		a := history[j.key]
		j.row.Samples = len(a)
		if len(a) == 0 {
			if j.limit <= 0 {
				j.limit = time.Hour
			}
			j.row.Estimate = *scoreCost(1, 1024, j.limit/5*2, false)
			continue
		}
		points := make([]int, len(a))
		j.limit = 0
		for i, p := range a {
			points[i] = p.row.Observed.Points
			j.limit = max(j.limit, p.end.Sub(p.start))
		}
		slices.Sort(points)
		j.row.Estimate = ResourceCost{1, points[len(points)/2], false}
	}
}

// Replay the observed claim opportunities, not an always-open machine.
// A delayed original job has precedence. Only backfill at actual claim ticks,
// never at an invented opening during a gap in host observations.
func replayShadow(ctx context.Context, jobs []*shadowJob) (ShadowReport, error) {
	out := ShadowReport{Schema: "dva-queue-shadow/1", Slots: 3, Budget: 150, Rows: []ShadowRow{}}
	slices.SortFunc(jobs, func(a, b *shadowJob) int {
		if c := a.arrival.Compare(b.arrival); c != 0 {
			return c
		}
		return strings.Compare(a.row.ID, b.row.ID)
	})
	predictShadow(jobs)
	order := slices.Clone(jobs)
	slices.SortStableFunc(order, func(a, b *shadowJob) int { return a.start.Compare(b.start) })
	type running struct {
		job *shadowJob
		end time.Time
	}
	var active []running
	started := map[*shadowJob]bool{}
	var actual, shadow []int64
	var now time.Time
	for next := 0; next < len(order); {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		tick := order[next].start
		if now.Before(tick) {
			now = tick
		}
		active = slices.DeleteFunc(active, func(r running) bool { return !r.end.After(now) })
		launch := func(j *shadowJob) bool {
			if len(active) >= out.Slots {
				return false
			}
			cost := j.row.Estimate.Points
			for _, r := range active {
				if r.job.key.repo == j.key.repo {
					return false
				}
				cost += r.job.row.Estimate.Points
			}
			if cost > out.Budget {
				return false
			}
			d := j.end.Sub(j.start)
			if now.Before(j.start) && len(active) > 0 {
				d += d / 5 * time.Duration(len(active))
			}
			active = append(active, running{j, now.Add(d)})
			started[j] = true
			j.row.ShadowMS = now.Sub(j.arrival).Milliseconds()
			return true
		}
		j := order[next]
		if !started[j] && !launch(j) {
			now = active[0].end
			for _, r := range active[1:] {
				if r.end.Before(now) {
					now = r.end
				}
			}
			continue
		}
		next++
		if !now.Equal(tick) || next < len(order) && !order[next].start.After(now) {
			continue
		}
		for _, p := range jobs {
			if len(active) >= out.Slots || p.arrival.Add(5*time.Minute).After(now) {
				break
			}
			if !started[p] && p.limit <= 10*time.Minute {
				launch(p)
			}
		}
	}
	for _, j := range jobs {
		r := j.row
		out.Rows = append(out.Rows, r)
		actual = append(actual, r.ActualMS)
		shadow = append(shadow, r.ShadowMS)
		out.ActualMean += float64(r.ActualMS)
		out.ShadowMean += float64(r.ShadowMS)
		if r.ActualMS > r.ShadowMS {
			out.Earlier++
		} else if r.ActualMS < r.ShadowMS {
			out.Later++
		}
	}
	if n := len(jobs); n > 0 {
		slices.Sort(actual)
		slices.Sort(shadow)
		out.ActualMean /= float64(n)
		out.ShadowMean /= float64(n)
		out.ActualP95 = actual[n-1-n/20]
		out.ShadowP95 = shadow[n-1-n/20]
	}
	return out, nil
}
