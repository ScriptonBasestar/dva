package cirun

import (
	"fmt"
	"testing"
	"time"
)

func stageRun(id string, names ...string) Report {
	r := insightRun()
	r.ID = id
	r.NativeStages = &NativeStageObservation{CollectionStatus: "available"}
	for i, name := range names {
		d := time.Duration(i+1) * time.Second
		end, text := r.StartedAt.Add(d), d.String()
		r.NativeStages.Stages = append(r.NativeStages.Stages, NativeStageSummary{
			ParentStep: "compile", StageName: name, InvocationID: fmt.Sprintf("%032x", i+1),
			StartedAt: &r.StartedAt, FinishedAt: &end, DurationText: &text, Status: "succeeded",
		})
	}
	return r
}

func TestNativeCostsAndObservedMixes(t *testing.T) {
	a := stageRun("a", "x", "y", "x")
	b := stageRun("b", "y", "x", "x")
	c := stageRun("c", "x", "y")
	other := stageRun("other", "x", "y")
	other.Steps[0].WorkerBudget = &WorkerBudget{DVAJobs: 2}
	parent := stageRun("parent", "x")
	parent.NativeStages.Stages[0].ParentStep = "lint"
	selection := HistorySelection{Runs: []Report{a, b, c, other, parent}}
	stats := DescribeTimings(selection)
	if len(stats.Groups) != 1 || len(stats.Groups[0].StageMixes) != 4 {
		t.Fatalf("%+v", stats.Groups)
	}
	mixes := stats.Groups[0].StageMixes
	if mixes[0].Elapsed.Count != 2 || mixes[0].Elapsed.P50 != nil || mixes[0].Stages[0].Total != "9s" {
		t.Fatalf("mixes %+v", mixes)
	}
	costs := stats.Native.Ranking
	if len(costs) != 3 || costs[0].Name != "x" || costs[0].Total != "11s" || costs[0].Runs != 4 || costs[0].Count != 6 || costs[0].Max != "3s" || costs[0].PeakRun != "a" || costs[2].Parent != "lint" {
		t.Fatalf("%+v", costs)
	}
	if *stats.Groups[0].Total.P50 != "9s" {
		t.Fatal("child durations changed elapsed time")
	}
	stats = DescribeTimingsWithGoal(selection, 9*time.Second)
	if stats.Goal.Samples != 5 || stats.Goal.Exceeded != 0 {
		t.Fatalf("%+v", stats.Goal)
	}
}

func TestNativeCostsExcludeIncompleteRunsWithoutLosingParent(t *testing.T) {
	partial := stageRun("partial", "x")
	partial.NativeStages.CollectionStatus = "partial"
	missing := stageRun("missing", "x", "y")
	missing.NativeStages.Stages[1].DurationText = nil
	bad := stageRun("bad", "x")
	bad.NativeStages.Stages[0].DurationText = new(string)
	reused := stageRun("reused", "x")
	reused.Steps[2].Reuse = &ReuseReport{Disposition: "reused"}
	failed := stageRun("failed", "x")
	failed.Status = "failed"
	selection := HistorySelection{Runs: []Report{partial, missing, bad, reused, failed, insightRun(), stageRun("empty")}}
	stats := DescribeTimings(selection)
	if len(stats.Native.Ranking) != 0 || stats.Excluded["incomplete_run"] != 1 {
		t.Fatalf("%+v", stats)
	}
	for _, reason := range []string{"incomplete_collection", "incomplete_stage", "invalid_duration", "invalid_identity", "missing", "empty"} {
		if stats.Native.Excluded[reason] != 1 {
			t.Fatalf("%s: %+v", reason, stats.Native)
		}
	}
	stats = DescribeTimingsWithGoal(selection, 8*time.Second)
	if stats.Goal.Samples != 6 || stats.Goal.Exceeded != 6 {
		t.Fatalf("%+v", stats.Goal)
	}
}

func TestTimingMixRetainsOnlyExplicitConditionSkips(t *testing.T) {
	r := stageRun("conditional", "x")
	selected := false
	s := &r.Steps[0]
	s.Status, s.SkipReason = "skipped", "condition-false"
	s.Condition = &ConditionReport{Outcome: "not-selected", Selected: &selected}
	unknown := insightRun()
	unknown.Steps[0].Status = "skipped"
	unknown.Steps[0].SkipReason = "dependency"
	stats := DescribeTimingsWithGoal(HistorySelection{Runs: []Report{r, insightRun(), unknown}}, time.Second)
	if len(stats.Groups) != 2 || stats.Goal.Samples != 2 || stats.Excluded["incomplete_step"] != 1 || len(stats.Native.Ranking) != 1 {
		t.Fatalf("%+v", stats)
	}
	if _, ok := stats.Groups[0].Steps["test"]; ok {
		t.Fatal("unselected check counted as execution")
	}
	selected = true
	if _, reason := timingKey(r); reason != "incomplete_step" {
		t.Fatal("conflicting condition accepted")
	}
	selected = false
	r.Steps = r.Steps[:1]
	if _, reason := timingKey(r); reason != "incomplete_run" {
		t.Fatal("empty selection accepted")
	}
}
