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
	SuccessOnlyMS  int64         `json:"success_only_runtime_ms"`
	PredictedMS    int64         `json:"predicted_runtime_ms"`
	Failures       int           `json:"failure_samples"`
	Early          int           `json:"early_failure_samples"`
	WindowMS       int64         `json:"window_wait_ms"`
	FailureOnlyMS  int64         `json:"failure_only_wait_ms"`
	ScoreOnlyMS    int64         `json:"score_only_wait_ms"`
	Score          float64       `json:"backfill_score,omitempty"`
	ID             string        `json:"request_id"`
	Class          string        `json:"actual_class"`
	SubmittedClass string        `json:"submitted_class"`
	Estimate       ResourceCost  `json:"predicted_cost"`
	Source         string        `json:"cost_source"`
	PeerSamples    int           `json:"peer_samples,omitempty"`
	Window         *shadowTick   `json:"claim_window,omitempty"`
	Samples        int           `json:"samples"`
	Observed       *ResourceCost `json:"observed_cost,omitempty"`
	FirstWaitMS    int64         `json:"first_claim_wait_ms"`
	RuntimeMS      int64         `json:"runtime_ms"`
	ActualMS       int64         `json:"actual_wait_ms"`
	PriorPoints    int           `json:"prior_points"`
	PriorMS        int64         `json:"prior_wait_ms"`
	CostOnlyMS     int64         `json:"cost_only_wait_ms"`
	ShadowMS       int64         `json:"shadow_wait_ms"`
}

func (r ShadowRow) knownClass() bool {
	return r.SubmittedClass == "light" || r.SubmittedClass == "heavy"
}

type ShadowReport struct {
	Schema     string         `json:"schema"`
	Slots      int            `json:"slots"`
	Budget     int            `json:"budget"`
	Excluded   int            `json:"excluded"`
	Missing    int            `json:"unverified_receipts"`
	ActualMean float64        `json:"actual_mean_ms"`
	ShadowMean float64        `json:"shadow_mean_ms"`
	ActualP95  int64          `json:"actual_p95_ms"`
	ShadowP95  int64          `json:"shadow_p95_ms"`
	Earlier    int            `json:"earlier"`
	Later      int            `json:"later"`
	Coverage   shadowCoverage `json:"window_coverage"`
	Rows       []ShadowRow    `json:"requests"`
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
	predicted           float64 // minutes, with failure correction
	bounds              ProfileLimits
	row                 ShadowRow
}

// A claim can be released before execution without incrementing Attempts.
// An older/truncated log may only have the start of the bound receipt.
func shadowStart(r QueueRequestRecord, report Report) time.Time {
	for i := len(r.DrainAttempts) - 1; i >= 0; i-- {
		if a := r.DrainAttempts[i]; a.Reason == RequestRunning {
			return a.At
		}
	}
	return report.StartedAt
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
		start := shadowStart(r, report)
		if start.Before(r.FirstClaimedAt) || !start.Before(r.FinishedAt) {
			continue
		}
		limit, _ := time.ParseDuration(r.Estimate.Timeout)
		j := &shadowJob{key: shadowKey{r.CommonDir, r.RelPath, r.Subproject, r.Profile, r.Fresh}, arrival: r.RequestedAt, start: start, end: r.FinishedAt, success: r.State == RequestPass, limit: limit}
		j.bounds.Timeout = limit
		j.bounds.WaitTimeout, _ = time.ParseDuration(r.Estimate.WaitTimeout)
		j.row = ShadowRow{ID: r.ID, Class: r.EffectiveEstimate().Class, SubmittedClass: r.Estimate.Class, Observed: observedCost(report), FirstWaitMS: r.FirstClaimedAt.Sub(j.arrival).Milliseconds(), RuntimeMS: j.end.Sub(start).Milliseconds(), ActualMS: start.Sub(j.arrival).Milliseconds()}
		jobs = append(jobs, j)
	}
	coverage := attachShadowWindows(ctx, filepath.Join(filepath.Dir(s.Dir), "resource-admission"), jobs)
	result, err := replayShadow(ctx, jobs)
	result.Coverage = coverage
	result.Excluded = len(records) - len(jobs)
	result.Missing = missing
	return result, err
}

// Cost uses measured successes. Duration also uses measured failures.
// Keep the most recent eight observations per checkout and invocation.
func predictShadow(jobs []*shadowJob) {
	finished := slices.Clone(jobs)
	slices.SortStableFunc(finished, func(a, b *shadowJob) int { return a.end.Compare(b.end) })
	history := map[shadowKey][]*shadowJob{}
	failures := map[shadowKey][]time.Duration{}
	durations := map[durationGroup][]time.Duration{}
	type peerKey struct {
		class, profile string
		fresh          bool
		timeout        time.Duration
	}
	peers := map[peerKey][]int{}
	keys := func(j *shadowJob) []peerKey {
		return []peerKey{{j.row.SubmittedClass, j.key.profile, j.key.fresh, j.bounds.Timeout}, {j.row.SubmittedClass, j.key.profile, j.key.fresh, 0}, {class: j.row.SubmittedClass}}
	}
	for _, j := range jobs {
		for len(finished) > 0 && !finished[0].end.After(j.arrival) {
			p := finished[0]
			finished = finished[1:]
			if p.row.Observed == nil || !p.row.Observed.Measured {
				continue
			}
			if !p.success {
				a := append(failures[p.key], p.end.Sub(p.start))
				failures[p.key] = a[max(0, len(a)-8):]
				continue
			}
			if p.row.knownClass() && p.bounds.Timeout > 0 {
				g := p.durationGroup()
				a := append(durations[g], p.end.Sub(p.start))
				durations[g] = a[max(0, len(a)-32):]
			}
			a := append(history[p.key], p)
			history[p.key] = a[max(0, len(a)-8):]
			if p.key.profile != "" && p.row.knownClass() {
				for i, k := range keys(p) {
					if i == 0 && k.timeout <= 0 {
						continue
					}
					points := append(peers[k], p.row.Observed.Points)
					peers[k] = points[max(0, len(points)-32):]
				}
			}
		}
		a := history[j.key]
		j.row.Samples = len(a)
		j.row.Early = 0
		j.row.Score = 0
		if len(a) == 0 {
			if j.limit <= 0 {
				j.limit = time.Hour
			}
			j.row.Estimate = *scoreCost(1, 1024, j.limit/5*2, false)
			j.row.PriorPoints = j.row.Estimate.Points
			j.row.Source = "timeout"
			// Peers predict cost only. Preserve the configured backfill time bound.
			for i, k := range keys(j) {
				if i == 0 && k.timeout <= 0 {
					continue
				}
				points := peers[k]
				if len(points) < 5 {
					continue
				}
				sorted := slices.Clone(points)
				slices.Sort(sorted)
				j.row.Source = []string{"profile_timeout", "profile", "class"}[i]
				j.row.PeerSamples = len(sorted)
				j.row.Estimate.Points = sorted[len(sorted)/2]
				break
			}
			j.predictDuration(failures[j.key], durations[j.durationGroup()])
			continue
		}
		j.row.Source = "exact"
		points := make([]int, len(a))
		j.limit = 0
		for i, p := range a {
			points[i] = p.row.Observed.Points
			j.limit = max(j.limit, p.end.Sub(p.start))
		}
		slices.Sort(points)
		j.row.Estimate = ResourceCost{1, points[len(points)/2], false}
		j.row.PriorPoints = j.row.Estimate.Points
		j.predictDuration(failures[j.key], nil)
	}
}

// Replay the observed claim opportunities, not an always-open machine.
// A delayed original job has precedence. Only backfill at actual claim ticks,
// never at an invented opening during a gap in host observations.
func replayShadow(ctx context.Context, jobs []*shadowJob) (ShadowReport, error) {
	slices.SortFunc(jobs, func(a, b *shadowJob) int {
		if c := a.arrival.Compare(b.arrival); c != 0 {
			return c
		}
		return strings.Compare(a.row.ID, b.row.ID)
	})
	predictShadow(jobs)
	// Freeze the cohort and predictions before comparing the variants.
	for _, variant := range []string{"prior", "cost", "windows", "failures", "score"} {
		if _, err := runShadow(ctx, jobs, variant); err != nil {
			return ShadowReport{}, err
		}
		for _, j := range jobs {
			switch variant {
			case "prior":
				j.row.PriorMS = j.row.ShadowMS
			case "cost":
				j.row.CostOnlyMS = j.row.ShadowMS
			case "windows":
				j.row.WindowMS = j.row.ShadowMS
			case "failures":
				j.row.FailureOnlyMS = j.row.ShadowMS
			case "score":
				j.row.ScoreOnlyMS = j.row.ShadowMS
			}
		}
	}
	return runShadow(ctx, jobs, "combined")
}

func runShadow(ctx context.Context, jobs []*shadowJob, variant string) (ShadowReport, error) {
	points := func(j *shadowJob) int {
		if variant == "prior" {
			return j.row.PriorPoints
		}
		return j.row.Estimate.Points
	}
	out := ShadowReport{Schema: "dva-queue-shadow/1", Slots: 3, Budget: 150, Rows: []ShadowRow{}}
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
			cost := points(j)
			for _, r := range active {
				if r.job.key.repo == j.key.repo {
					return false
				}
				cost += points(r.job)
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
		if len(active) >= out.Slots {
			continue
		}
		if variant == "score" || variant == "combined" {
			for _, c := range rankedShadow(jobs, started, now, j.row.Window, variant == "combined") {
				if launch(c.job) && variant == "combined" {
					c.job.row.Score = c.score
				}
				if len(active) >= out.Slots {
					break
				}
			}
			continue
		}
		for _, p := range jobs {
			if len(active) >= out.Slots || p.arrival.Add(5*time.Minute).After(now) {
				break
			}
			if started[p] || (variant != "prior" && !p.row.knownClass()) {
				continue
			}
			minutes := p.limit.Minutes()
			if variant == "failures" {
				minutes = p.predicted
			}
			if minutes <= 10 && (variant == "prior" || variant == "cost" || !j.row.Window.blocks(now, p)) {
				launch(p)
			}
		}
	}
	if variant != "combined" {
		return out, nil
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
