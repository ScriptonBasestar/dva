package cirun

import (
	"fmt"
	"testing"
)

func TestStepResourceDistributions(t *testing.T) {
	var runs []Report
	for i := int64(1); i <= 20; i++ {
		peak := i * 100
		runs = append(runs, Report{Steps: []StepReport{{Name: "build", WorkerBudget: &WorkerBudget{ToolJobs: 4},
			Reuse:           &ReuseReport{Disposition: "executed"},
			OSWaitResources: &OSWaitResources{CollectionStatus: "available", UserCPU: fmt.Sprintf("%ds", i), SystemCPU: "1s", PeakRSSBytes: &peak}}}})
	}
	runs = append(runs, Report{Steps: []StepReport{
		{Name: "build", WorkerBudget: &WorkerBudget{ToolJobs: 4}, Reuse: &ReuseReport{Disposition: "reused"}},
		{Name: "build", WorkerBudget: &WorkerBudget{ToolJobs: 4}, Reuse: &ReuseReport{Disposition: "executed"}},
		{Name: "build", Reuse: &ReuseReport{Disposition: "executed"}},
		{Name: "build", WorkerBudget: &WorkerBudget{ToolJobs: 1}, Reuse: &ReuseReport{Disposition: "executed"}, OSWaitResources: &OSWaitResources{CollectionStatus: "available", UserCPU: "bad", SystemCPU: "1s"}},
	}})
	groups := describeStepResources(runs)
	if len(groups) != 3 {
		t.Fatalf("worker budgets merged: %+v", groups)
	}
	for _, g := range groups {
		if g.Workers == nil {
			if g.Excluded["worker_budget_unknown"] != 1 || g.CPU.Count != 0 {
				t.Fatalf("unknown: %+v", g)
			}
			continue
		}
		if g.Workers.ToolJobs == 1 {
			if g.CPU.Count != 0 || g.RSS.Count != 0 || g.Excluded["cpu_unknown"] != 1 || g.Excluded["rss_unknown"] != 1 {
				t.Fatalf("missing: %+v", g)
			}
			continue
		}
		if g.CPU.Count != 20 || *g.CPU.P50 != "11s" || *g.CPU.P95 != "20s" || g.RSS.Count != 20 || *g.RSS.P50 != 1000 || *g.RSS.P95 != 1900 || g.Excluded["execution_not_observed"] != 1 || g.Excluded["resources_unavailable"] != 1 {
			t.Fatalf("distributions: %+v", g)
		}
	}
}

func TestMeasuredStepWithoutReuseDeclaration(t *testing.T) {
	peak := int64(100)
	step := StepReport{Name: "plain", WorkerBudget: &WorkerBudget{ToolJobs: 1},
		OSWaitResources: &OSWaitResources{CollectionStatus: "available", UserCPU: "1s", SystemCPU: "0s", PeakRSSBytes: &peak}}
	got := describeStepResources([]Report{{Steps: []StepReport{step}}})
	if len(got) != 1 || got[0].CPU.Count != 1 || got[0].RSS.Count != 1 {
		t.Fatalf("missing ordinary step: %+v", got)
	}
}

func TestStepResourceMinimumSamples(t *testing.T) {
	for _, count := range []int{0, 2, 3, 19, 20} {
		values := make([]int64, count)
		d := byteDistribution(values)
		if (d.P50 != nil) != (count >= 3) || (d.P95 != nil) != (count >= 20) {
			t.Fatalf("count=%d result=%+v", count, d)
		}
	}
}
