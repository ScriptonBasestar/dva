package cirun

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"time"
)

// StageCost counts observations, not invocations proved by the executor.
// Parallel children can overlap. Their sum is never added to parent elapsed time.
type StageCost struct {
	Parent    string `json:"parent_step"`
	Name      string `json:"stage_name"`
	Count     int    `json:"count"`
	Runs      int    `json:"runs"`
	Total     string `json:"cumulative"`
	Max       string `json:"max"`
	PeakRun   string `json:"peak_run_id"`
	sum, peak time.Duration
}

type StageMix struct {
	LatestRunID string             `json:"latest_run_id"`
	Elapsed     TimingDistribution `json:"elapsed"`
	Stages      []StageCost        `json:"stages"`
}

type StageAnalysis struct {
	Ranking  []StageCost    `json:"ranking"`
	Excluded map[string]int `json:"excluded_runs"`
}

type stageID struct{ Parent, Name string }
type stageSample struct {
	stageID
	duration time.Duration
}

type stageTotals map[stageID]*StageCost

func (totals stageTotals) add(samples []stageSample, id string) {
	seen := make(map[stageID]bool)
	for _, s := range samples {
		key := s.stageID
		c := totals[key]
		if c == nil {
			c = &StageCost{Parent: s.Parent, Name: s.Name}
			totals[key] = c
		}
		if !seen[key] {
			c.Runs++
			seen[key] = true
		}
		if c.Count == 0 || s.duration > c.peak {
			c.peak, c.PeakRun = s.duration, id
			c.Max = s.duration.String()
		}
		c.Count++
		if s.duration > math.MaxInt64-c.sum || c.Total == "overflow" {
			c.Total = "overflow"
		} else {
			c.sum += s.duration
			c.Total = c.sum.String()
		}
	}
}

func (totals stageTotals) ranked() []StageCost {
	rows := make([]StageCost, 0, len(totals))
	for _, c := range totals {
		rows = append(rows, *c)
	}
	slices.SortFunc(rows, func(a, b StageCost) int {
		return cmp.Or(cmp.Compare(b.sum, a.sum), cmp.Compare(a.Parent, b.Parent), cmp.Compare(a.Name, b.Name))
	})
	return rows
}

// A missing pair spoils the observed mix for this run. Never infer that an
// unreported check was not selected, or group partial samples with complete ones.
func observedStages(r Report) ([]stageSample, string) {
	o := r.NativeStages
	if o == nil {
		return nil, "missing"
	}
	if o.CollectionStatus != "available" || o.EventsOmitted != 0 || o.InvalidEvents != 0 {
		return nil, "incomplete_collection"
	}
	if len(o.Stages) == 0 {
		return nil, "empty"
	}
	parents := make(map[string]bool, len(r.Steps))
	for _, s := range r.Steps {
		parents[s.Name] = s.Status == "succeeded" && (s.Reuse == nil || s.Reuse.Disposition != "reused")
	}
	seen := make(map[string]bool)
	samples := make([]stageSample, 0, len(o.Stages))
	for _, s := range o.Stages {
		if !parents[s.ParentStep] || !validNativeParentName(s.ParentStep) || !nativeStageNamePattern.MatchString(s.StageName) ||
			!nativeInvocationPattern.MatchString(s.InvocationID) || seen[s.InvocationID] {
			return nil, "invalid_identity"
		}
		seen[s.InvocationID] = true
		if s.Status != "succeeded" || s.StartedAt == nil || s.FinishedAt == nil || s.DurationText == nil {
			return nil, "incomplete_stage"
		}
		d, err := time.ParseDuration(*s.DurationText)
		if err != nil || d < 0 || !s.StartedAt.Add(d).Equal(*s.FinishedAt) {
			return nil, "invalid_duration"
		}
		samples = append(samples, stageSample{stageID{s.ParentStep, s.StageName}, d})
	}
	return samples, ""
}

// Preserve multiplicity but ignore invocation order and random identifiers.
// The enclosing TimingGroup already separates host, profile and reuse policy.
func stageMixKey(r Report, samples []stageSample) string {
	ids := make([]stageID, len(samples))
	for i, s := range samples {
		ids[i] = s.stageID
	}
	slices.SortFunc(ids, func(a, b stageID) int {
		return cmp.Or(cmp.Compare(a.Parent, b.Parent), cmp.Compare(a.Name, b.Name))
	})
	workers := make(map[string]*WorkerBudget)
	for _, step := range r.Steps {
		workers[step.Name] = step.WorkerBudget
	}
	b, _ := json.Marshal([]any{ids, workers})
	return string(b)
}

func describeStages(runs []Report, all stageTotals, excluded map[string]int) []StageMix {
	type bucket struct {
		id      string
		elapsed []time.Duration
		totals  stageTotals
	}
	groups := map[string]*bucket{}
	var order []*bucket
	for _, r := range runs {
		samples, reason := observedStages(r)
		if reason != "" {
			excluded[reason]++
			continue
		}
		key := stageMixKey(r, samples)
		g := groups[key]
		if g == nil {
			g = &bucket{id: r.ID, totals: stageTotals{}}
			groups[key] = g
			order = append(order, g)
		}
		g.elapsed = append(g.elapsed, r.Duration)
		g.totals.add(samples, r.ID)
		all.add(samples, r.ID)
	}
	mixes := make([]StageMix, 0, len(order))
	for _, g := range order {
		mixes = append(mixes, StageMix{g.id, distribution(g.elapsed), g.totals.ranked()})
	}
	return mixes
}

// DurationGoal is a query-only comparison. It never alters admission or timeouts.
type DurationGoal struct {
	Target   string `json:"target"`
	Samples  int    `json:"samples"`
	Exceeded int    `json:"exceeded"`
}
