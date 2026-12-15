package cirun

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func insightRun() Report {
	start := time.Unix(100, 0)
	r := Report{ID: strings.Repeat("a", 32), Root: "/repo", Profile: "full", Status: "succeeded", StartedAt: start, FinishedAt: start.Add(9 * time.Second), Duration: 9 * time.Second,
		Provenance:    &ReceiptProvenance{ProfileSHA256: strings.Repeat("a", 64)},
		Observability: &Observability{OS: "linux", Arch: "arm64", Host: "host", ExecutorRevision: "abc", CacheCondition: "unknown", Dependencies: map[string][]string{"compile": {}, "lint": {}, "test": {"lint", "compile"}}}}
	for i, n := range []string{"test", "lint", "compile"} {
		d := time.Duration(i+1) * time.Second
		r.Steps = append(r.Steps, StepReport{Name: n, Status: "succeeded", StartedAt: start, FinishedAt: start.Add(d), Duration: d})
	}
	return r
}

func TestDependencyPathDoesNotSumParallelSiblings(t *testing.T) {
	r := insightRun()
	p := DependencyPath(r)
	if p == nil || p.Duration != "4s" || strings.Join(p.Steps, "/") != "compile/test" {
		t.Fatalf("path=%+v", p)
	}
	for _, d := range [][]string{{"test"}, {"absent"}} {
		r.Observability.Dependencies["compile"] = d
		if DependencyPath(r) != nil {
			t.Fatal("incomplete DAG accepted")
		}
	}
	r.Observability = nil
	if DependencyPath(r) != nil {
		t.Fatal("legacy DAG inferred")
	}
}

func TestTimingDistributionsSplitConfigurationsAndExcludeFailures(t *testing.T) {
	s := HistorySelection{}
	for i := 1; i <= 20; i++ {
		r := insightRun()
		r.Duration = time.Duration(i) * time.Second
		r.FinishedAt = r.StartedAt.Add(r.Duration)
		s.Runs = append(s.Runs, r)
	}
	other := insightRun()
	other.Provenance.ProfileSHA256 = strings.Repeat("b", 64)
	failed := insightRun()
	failed.Status = "failed"
	reused := insightRun()
	reused.Steps[0].Reuse = &ReuseReport{Disposition: "reused"}
	s.Runs = append(s.Runs, other, failed, reused, Report{})
	got := DescribeTimings(s)
	if len(got.Groups) != 3 || got.Excluded["missing_identity"] != 1 || got.Excluded["incomplete_run"] != 1 || got.Groups[1].Total.P50 != nil {
		t.Fatalf("%+v", got)
	}
	d := got.Groups[0].Total
	if d.Count != 20 || d.P50 == nil || *d.P50 != "10s" || d.P95 == nil || *d.P95 != "19s" {
		t.Fatalf("%+v", d)
	}
}

func TestHistoryQueryBoundsAndUniquePrefixes(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("private receipt reader")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		r := insightRun()
		r.ID = fmt.Sprintf("abcdef12%024x", i)
		r.StartedAt = time.Unix(100+int64(i), 0)
		if i == 2 {
			r.Status = "failed"
		}
		if err := writeReport(dir, r); err != nil {
			t.Fatal(err)
		}
	}
	q := HistoryQuery{Root: "/repo", Profile: "full", Since: time.Unix(101, 0), Status: "succeeded", Limit: 1}
	got, err := q.Read(t.Context(), dir)
	if err != nil || len(got.Runs) != 1 || got.Runs[0].StartedAt.Unix() != 101 || got.Summary(time.Now()).SelectionCount != 1 {
		t.Fatalf("got=%+v err=%v", got, err)
	}
	q.Since = time.Time{}
	q.Status = ""
	latest, e := q.Read(t.Context(), dir)
	if e != nil || len(latest.Runs) != 1 || latest.Runs[0].StartedAt.Unix() != 102 {
		t.Fatalf("latest=%+v err=%v", latest, e)
	}
	for _, id := range []string{"abcdef12", "../bad", "eeeeeeee"} {
		if _, err := ReadRun(t.Context(), dir, id); err == nil {
			t.Fatalf("accepted %s", id)
		}
	}
	if _, err := ReadRun(t.Context(), dir, got.Runs[0].ID); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkHistorySelection(b *testing.B) {
	for _, size := range []int{1000, 10000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			r := make([]Report, size)
			for i := range r {
				r[i] = insightRun()
				r[i].StartedAt = time.Unix(int64(i), 0)
			}
			q := HistoryQuery{Root: "/repo", Profile: "full", Limit: 20}
			b.ReportAllocs()
			for b.Loop() {
				if len(q.Filter(r)) != 20 {
					b.Fatal("selection")
				}
			}
		})
	}
}

func TestRecentMedianAndAdmissionSampleCounts(t *testing.T) {
	var s HistorySelection
	for i := 1; i <= 6; i++ {
		r := insightRun()
		r.StartedAt = r.StartedAt.Add(time.Duration(i) * time.Hour)
		r.Duration = time.Duration(i) * time.Second
		r.FinishedAt = r.StartedAt.Add(r.Duration)
		wait := "300ms"
		r.Admission = &AdmissionObservation{WaitDuration: &wait}
		if i == 1 {
			r.Admission.WaitDuration = nil
		}
		s.Runs = append(s.Runs, r)
	}
	g := DescribeTimings(s).Groups[0]
	if g.Total.RecentMedianChange == nil || *g.Total.RecentMedianChange != "3s" || g.Wait.Count != 5 || g.Wait.RecentMedianChange != nil || g.Execution.Count != 0 {
		t.Fatalf("%+v", g)
	}
}

func TestAdmissionOutcomesIncludeTimeoutsWithoutPollutingSuccessfulTimings(t *testing.T) {
	makeReport := func(id, wait, device string) Report {
		return Report{ID: id, Status: "timed_out", Admission: &AdmissionObservation{
			Class: "heavy", Priority: "interactive", PolicyFingerprint: "p", Outcome: "wait_timeout",
			WaitDuration: &wait, DeviceWaitDuration: &device,
		}}
	}
	a, b, c := makeReport("a", "5m", "1ms"), makeReport("b", "2m", "3ms"), makeReport("c", "bad", "-1s")
	other := makeReport("d", "0s", "0s")
	other.Admission.PolicyFingerprint = "q"
	ok := insightRun()
	ok.Admission = &AdmissionObservation{Class: "heavy", Priority: "interactive", PolicyFingerprint: "p", Outcome: "acquired"}
	got := DescribeTimings(HistorySelection{Runs: []Report{a, b, c, other, ok, {}}})
	if got.MissingAdmission != 1 || len(got.Admission) != 3 || len(got.Groups) != 1 || got.Groups[0].Total.Count != 1 {
		t.Fatalf("%+v", got)
	}
	row := got.Admission[0]
	if row.Attempts != 3 || row.Resource.Count != 2 || row.Device.Count != 2 ||
		row.Resource.RunID != "a" || *row.Resource.Max != "5m0s" || row.Device.RunID != "b" || *row.Device.Max != "3ms" {
		t.Fatalf("%+v", row)
	}
	if got.Admission[1].Resource.Count != 1 || *got.Admission[1].Resource.Max != "0s" || got.Admission[2].Resource.Max != nil {
		t.Fatalf("%+v", got.Admission)
	}
}

func TestStatsReportUnassignedOutsideRepositorySelection(t *testing.T) {
	s := HistorySelection{selector: summarySelector{repositoryID: "repo", profile: "commit"}}
	for _, r := range []Report{
		{Profile: "commit", Status: "timed_out"},
		{Profile: "full", Status: "timed_out"},
		{Profile: "commit", Observability: &Observability{RepositoryLocalID: "other"}},
		{Profile: "commit", Observability: &Observability{RepositoryLocalID: "repo"}},
	} {
		if s.selector.matches(&r) {
			s.Runs = append(s.Runs, r)
		}
	}
	stats := DescribeTimings(s)
	if stats.ProfileUnassigned != 1 || stats.Selected != 1 || stats.MissingAdmission != 1 || len(stats.Admission) != 0 {
		t.Fatalf("%+v", stats)
	}
}

func TestVerificationCountsKeepMixedFailuresAndGateStatus(t *testing.T) {
	r := insightRun()
	r.Status = "failed"
	r.Steps = []StepReport{
		{Status: "failed", UnverifiedExitCode: 3},
		{Status: "failed", UnverifiedExitCode: 4},
		{Status: "failed", LaunchFailed: true, UnverifiedExitCode: 4},
		{Status: "failed", UnverifiedExitCode: 124},
		{Status: "timed_out", UnverifiedExitCode: 3},
		{Status: "succeeded", UnverifiedExitCode: 3},
		{Status: "failed"},
	}
	want := VerificationCounts{UnverifiedRuns: 1, UnverifiedSteps: 2, OtherFailedSteps: 4}
	selection := HistorySelection{Runs: []Report{r}}
	stats := DescribeTimings(selection)
	summary := selection.Summary(time.Now())
	if r.Verification() != want || stats.Verification != want || summary.Verification != want ||
		stats.Status["failed"] != 1 || summary.StatusCounts["failed"] != 1 || len(stats.Groups) != 0 {
		t.Fatalf("counts=%+v stats=%+v summary=%+v", r.Verification(), stats, summary)
	}
	for i, step := range projectHistoryRun(r).Steps {
		if step.UnverifiedExitCode != []int{3, 4, 0, 0, 0, 0, 0}[i] {
			t.Fatalf("step %d: %+v", i, step)
		}
	}
}
