package cirun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"
)

type PathTiming struct {
	Steps    []string `json:"steps"`
	Duration string   `json:"duration"`
}

// DependencyPath is a lower bound. It excludes scheduler delays and native children.
func DependencyPath(r Report) *PathTiming {
	if r.Status != "succeeded" || r.Observability == nil || len(r.Steps) == 0 || len(r.Observability.Dependencies) != len(r.Steps) {
		return nil
	}
	deps := r.Observability.Dependencies
	remaining := map[string]int{}
	children := map[string][]string{}
	weights := map[string]time.Duration{}
	best := map[string]time.Duration{}
	prev := map[string]string{}
	var ready []string
	for _, s := range r.Steps {
		d, ok := deps[s.Name]
		if _, dup := weights[s.Name]; !ok || dup || s.Name == "" || s.Status != "succeeded" || s.FinishedAt.IsZero() || s.Duration < 0 {
			return nil
		}
		weights[s.Name] = s.Duration
		remaining[s.Name] = len(d)
		if len(d) == 0 {
			ready = append(ready, s.Name)
		}
		for _, p := range d {
			children[p] = append(children[p], s.Name)
		}
	}
	end := ""
	for i := 0; i < len(ready); i++ {
		n := ready[i]
		best[n] += weights[n]
		if best[n] < 0 {
			return nil
		}
		if end == "" || best[n] > best[end] {
			end = n
		}
		for _, c := range children[n] {
			if prev[c] == "" || best[n] > best[c] {
				best[c] = best[n]
				prev[c] = n
			}
			remaining[c]--
			if remaining[c] == 0 {
				ready = append(ready, c)
			}
		}
	}
	if len(ready) != len(weights) {
		return nil
	}
	path := &PathTiming{Duration: best[end].String()}
	for n := end; n != ""; n = prev[n] {
		path.Steps = append(path.Steps, n)
	}
	for i, j := 0, len(path.Steps)-1; i < j; i, j = i+1, j-1 {
		path.Steps[i], path.Steps[j] = path.Steps[j], path.Steps[i]
	}
	return path
}

type TimingDistribution struct {
	RecentMedianChange *string `json:"recent_median_change"`
	Count              int     `json:"count"`
	P50                *string `json:"p50"`
	P95                *string `json:"p95"`
}

func distribution(values []time.Duration) TimingDistribution {
	// Input is newest first. Compare disjoint triples before sorting.
	var change *string
	if len(values) >= 6 {
		median := func(v []time.Duration) time.Duration {
			triple := [3]time.Duration(v)
			slices.Sort(triple[:])
			return triple[1]
		}
		diff := (median(values[:3]) - median(values[3:6])).String()
		change = &diff
	}
	slices.Sort(values)
	n := len(values)
	percentile := func(p, minSamples int) *string {
		if n < minSamples {
			return nil
		}
		v := values[(n*p+99)/100-1].String()
		return &v
	}
	return TimingDistribution{Count: n, P50: percentile(50, 3), P95: percentile(95, 20), RecentMedianChange: change}
}

type TimingGroup struct {
	StageMixes  []StageMix                    `json:"observed_stage_mixes"`
	Resources   []ResourceDistribution        `json:"step_resources"`
	LatestRunID string                        `json:"latest_run_id"`
	Wait        TimingDistribution            `json:"admission_wait"`
	Execution   TimingDistribution            `json:"execution"`
	Key         string                        `json:"key"`
	Cache       string                        `json:"cache_condition"`
	Total       TimingDistribution            `json:"elapsed"`
	Steps       map[string]TimingDistribution `json:"steps"`
}

// AdmissionSummary covers all selected receipts, independently of success-only timings.
type AdmissionSummary struct {
	Class    string   `json:"class"`
	Priority string   `json:"priority"`
	Policy   string   `json:"policy_fingerprint"`
	Outcome  string   `json:"outcome"`
	Attempts int      `json:"attempts"`
	Device   WaitPeak `json:"device_wait"`
	Resource WaitPeak `json:"resource_wait"`
}

type WaitPeak struct {
	Count int     `json:"count"`
	Max   *string `json:"max"`
	RunID string  `json:"run_id,omitempty"`
	peak  time.Duration
}

func (p *WaitPeak) observe(id string, raw *string) {
	if raw == nil {
		return
	}
	d, err := time.ParseDuration(*raw)
	if err != nil || d < 0 {
		return
	}
	p.Count++
	if p.Max == nil || d > p.peak {
		value := d.String()
		p.Max, p.RunID, p.peak = &value, id, d
	}
}

type TimingStats struct {
	Native            StageAnalysis      `json:"native_stage_costs"`
	Goal              *DurationGoal      `json:"duration_goal,omitempty"`
	Verification      VerificationCounts `json:"verification"`
	ProfileUnassigned int                `json:"profile_unassigned_repository_id"`
	Admission         []AdmissionSummary `json:"admission_outcomes"`
	MissingAdmission  int                `json:"missing_admission"`
	Schema            string             `json:"schema"`
	Selected          int                `json:"selected"`
	Status            map[string]int     `json:"status_counts"`
	Excluded          map[string]int     `json:"excluded_by_reason"`
	ReadExclusions    map[string]int     `json:"read_exclusions"`
	Groups            []TimingGroup      `json:"observed_groups"`
}

// Only an explicit negative condition is a complete selection decision.
// A failed prerequisite, missing observation or cancellation is not one.
func notSelected(s StepReport) bool {
	return s.Status == "skipped" && s.SkipReason == "condition-false" && s.Reuse == nil &&
		s.Condition != nil && s.Condition.Outcome == "not-selected" && s.Condition.Selected != nil && !*s.Condition.Selected
}

// Descriptive samples share the recorded profile, executor, host and step dispositions.
// This does not establish equal tool caches, source trees or external resource load.
func timingKey(r Report) (string, string) {
	o := r.Observability
	if o == nil || r.Provenance == nil || r.Provenance.ProfileSHA256 == "" || o.Host == "" || o.Arch == "" || o.OS == "" || o.ExecutorRevision == "" || o.ExecutorRevision == "unknown" {
		return "", "missing_identity"
	}
	if r.Status != "succeeded" || r.StartedAt.IsZero() || r.FinishedAt.Before(r.StartedAt) || r.Duration <= 0 || len(r.Steps) == 0 {
		return "", "incomplete_run"
	}
	parts := []string{r.Profile, r.Subproject, r.Provenance.ProfileSHA256, r.Provenance.Trigger, o.RepositoryLocalID, o.Host, o.Arch, o.OS, o.ExecutorRevision, o.CacheCondition}
	if o.RepositoryLocalID == "" {
		parts = append(parts, r.Root)
	}
	if r.Fresh {
		parts = append(parts, "fresh")
	}
	if r.Admission != nil {
		parts = append(parts, r.Admission.PolicyFingerprint)
	}
	dispositions := map[string]string{}
	selected := false
	for _, s := range r.Steps {
		if s.Name == "" || (s.Status != "succeeded" && !notSelected(s)) || s.FinishedAt.IsZero() || s.Duration < 0 {
			return "", "incomplete_step"
		}
		if _, exists := dispositions[s.Name]; exists {
			return "", "duplicate_step"
		}
		if notSelected(s) {
			dispositions[s.Name] = "condition-false"
			continue
		}
		selected = true
		dispositions[s.Name] = "unknown"
		if s.Reuse != nil {
			dispositions[s.Name] = s.Reuse.Disposition
		}
	}
	if !selected {
		return "", "incomplete_run"
	}
	b, _ := json.Marshal([]any{parts, dispositions})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), ""
}

func DescribeTimings(s HistorySelection) TimingStats {
	return DescribeTimingsWithGoal(s, 0)
}

// DescribeTimingsWithGoal also counts eligible runs exceeding a positive elapsed goal.
func DescribeTimingsWithGoal(s HistorySelection, target time.Duration) TimingStats {
	out, _ := describeTimings(s, target, true)
	return out
}

// DescribeTimingOverview keeps the selection and ranking but skips per-group
// distributions, worker budgets and stage mixes that the summary never emits.
func DescribeTimingOverview(s HistorySelection, target time.Duration) (TimingStats, int) {
	return describeTimings(s, target, false)
}

func describeTimings(s HistorySelection, target time.Duration, detail bool) (TimingStats, int) {
	out := TimingStats{Schema: "dva-ci-stats/1", Selected: len(s.Runs), Status: map[string]int{}, Excluded: map[string]int{}, ReadExclusions: s.Excluded, Groups: []TimingGroup{}}
	if target > 0 {
		out.Goal = &DurationGoal{Target: target.String()}
	}
	totalsByStage := stageTotals{}
	out.Native.Excluded = map[string]int{}
	groups := map[string][]Report{}
	var keys []string
	out.ProfileUnassigned = s.Unassigned()
	out.Admission = []AdmissionSummary{}
	byAdmission := map[[4]string]int{}
	for _, r := range s.Runs {
		if a := r.Admission; a != nil {
			key := [4]string{a.Class, a.Priority, a.PolicyFingerprint, a.Outcome}
			i, found := byAdmission[key]
			if !found {
				i = len(out.Admission)
				byAdmission[key] = i
				out.Admission = append(out.Admission, AdmissionSummary{
					Class: a.Class, Priority: a.Priority, Policy: a.PolicyFingerprint, Outcome: a.Outcome,
				})
			}
			row := &out.Admission[i]
			row.Attempts++
			row.Device.observe(r.ID, a.DeviceWaitDuration)
			row.Resource.observe(r.ID, a.WaitDuration)
		} else {
			out.MissingAdmission++
		}
		out.Status[r.Status]++
		out.Verification.add(r)
		k, reason := timingKey(r)
		if reason != "" {
			out.Excluded[reason]++
			continue
		}
		if out.Goal != nil {
			out.Goal.Samples++
			if r.Duration > target {
				out.Goal.Exceeded++
			}
		}
		if len(groups[k]) == 0 {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], r)
	}
	for _, key := range keys {
		runs := groups[key]
		slices.SortStableFunc(runs, func(a, b Report) int { return b.StartedAt.Compare(a.StartedAt) })
		if !detail {
			for _, r := range runs {
				if samples, reason := observedStages(r); reason != "" {
					out.Native.Excluded[reason]++
				} else {
					totalsByStage.add(samples, r.ID)
				}
			}
			continue
		}
		g := TimingGroup{LatestRunID: runs[0].ID, Key: key, Cache: runs[0].Observability.CacheCondition, Steps: map[string]TimingDistribution{}}
		g.Resources = describeStepResources(runs)
		g.StageMixes = describeStages(runs, totalsByStage, out.Native.Excluded)
		var totals, waits, executions []time.Duration
		steps := map[string][]time.Duration{}
		for _, r := range runs {
			totals = append(totals, r.Duration)
			if a := r.Admission; a != nil {
				waits = appendObservedTime(waits, a.WaitDuration)
				executions = appendObservedTime(executions, a.ExecutionDuration)
			}
			for _, step := range r.Steps {
				if !notSelected(step) {
					steps[step.Name] = append(steps[step.Name], step.Duration)
				}
			}
		}
		g.Total = distribution(totals)
		g.Wait = distribution(waits)
		g.Execution = distribution(executions)
		for name, v := range steps {
			g.Steps[name] = distribution(v)
		}
		out.Groups = append(out.Groups, g)
	}
	out.Native.Ranking = totalsByStage.ranked()
	return out, len(keys)
}

func appendObservedTime(values []time.Duration, v *string) []time.Duration {
	if v != nil {
		if d, err := time.ParseDuration(*v); err == nil && d >= 0 {
			return append(values, d)
		}
	}
	return values
}
