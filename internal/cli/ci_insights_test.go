package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestCIDetailJSONPreservesStandardEvidenceAndLegacyOmission(t *testing.T) {
	passed := false
	r := cirun.Report{
		ID: "run", Profile: "commit", Status: "failed",
		Contract: "engineering-ci/1", ContractRevision: "rev-123",
		Entrypoint: "commit", Scope: "partial", Satisfied: &passed,
	}
	data, err := json.Marshal(describeRun(r))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"contract": "engineering-ci/1", "contract_revision": "rev-123",
		"entrypoint": "commit", "scope": "partial", "satisfied": false,
	} {
		if got[key] != want {
			t.Errorf("%s = %#v, want %#v", key, got[key], want)
		}
	}

	legacy, err := json.Marshal(describeRun(cirun.Report{ID: "legacy", Profile: "full", Status: "passed"}))
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(legacy, &got); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"contract", "contract_revision", "entrypoint", "scope", "satisfied"} {
		if _, ok := got[key]; ok {
			t.Errorf("legacy JSON unexpectedly contains %q: %s", key, legacy)
		}
	}
}

func TestCIHistoryFilterValidationBeforeRead(t *testing.T) {
	for _, args := range [][]string{{"--status", "faield"}, {"--limit", "10001"}, {"--limit", "0"}, {"--since", "-1h"}, {"--since", "xd"}, {"--status="}, {"--root", "/a", "--repository-local-id", "current"}} {
		cmd := newCIHistoryCommand(func(string) ([]cirun.Report, error) { t.Fatal("read invalid query"); return nil, nil })
		cmd.SetArgs(args)
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		if err := cmd.Execute(); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestCICompareAlignsMissingAndChangedSteps(t *testing.T) {
	before, after := "2s", "1s"
	a := ciDetail{Steps: []cirun.HistoryStep{{Name: "test", Duration: &before}, {Name: "old", Duration: &before}}}
	b := ciDetail{Steps: []cirun.HistoryStep{{Name: "add", Duration: &after}, {Name: "test", Duration: &after}}}
	d := compareSteps(a, b)
	if len(d) != 3 || d[0].Delta != nil || d[1].Delta != nil || d[2].Delta == nil || *d[2].Delta != "-1s" {
		t.Fatalf("delta=%+v", d)
	}
}

func TestCICompareReuseEvidence(t *testing.T) {
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	run := func(key, engine, reason string) ciDetail {
		return describeRun(cirun.Report{Steps: []cirun.StepReport{{Name: "lint", Reuse: &cirun.ReuseReport{
			Key: key, EngineSHA256: engine, Disposition: "executed", Reason: reason,
		}}}})
	}
	before := run(a, a, "miss")
	for _, tc := range []struct {
		after                ciDetail
		key, engine, outcome string
	}{
		{run(b, b, "miss"), "changed", "changed", "executed: miss"},
		{run(b, "", "miss"), "changed", "unknown", "executed: miss"},
		{run(a, a, "expired cache"), "same", "same", "executed: expired cache"},
		{run("invalid", a, "private payload"), "unknown", "same", "executed"},
	} {
		got := compareSteps(before, tc.after)[0]
		if got.ReuseKey != tc.key || got.Engine != tc.engine || got.AfterReuse != tc.outcome {
			t.Errorf("comparison = %+v", got)
		}
	}
}

func TestCIDetailTableOmitsRawErrors(t *testing.T) {
	r := cirun.Report{ID: "id", Profile: "full", Error: "hidden failure payload", Steps: []cirun.StepReport{{Name: "lint\033[2J", Status: "running"}}}
	var buf bytes.Buffer
	if err := printDetail(&buf, describeRun(r)); err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	if strings.Contains(text, "hidden") || strings.Contains(text, "\033") || !strings.Contains(text, "lint") || !strings.Contains(text, "-") {
		t.Fatalf("text=%q", text)
	}
}

func TestCIReadOnlyCommandContract(t *testing.T) {
	if !strings.Contains(ciCmd.Long, "Local receipt commands: history, show, compare, stats (read-only v1)") {
		t.Fatal("missing read-only contract")
	}
	for _, name := range []string{"history", "show", "compare", "stats"} {
		cmd, _, err := ciCmd.Find([]string{name})
		if err != nil || cmd.Name() != name || cmd.Flags().Lookup("queue") != nil || cmd.Flags().Lookup("fresh") != nil {
			t.Fatalf("bad routing: %s", name)
		}
	}
}

func TestHistoryTableDistinguishesPendingSteps(t *testing.T) {
	var b bytes.Buffer
	now := time.Now()
	r := cirun.Report{ID: "12345678", Steps: []cirun.StepReport{{StartedAt: now, FinishedAt: now}, {Status: "pending"}}}
	if err := printHistoryTable(&b, cirun.HistorySelection{Runs: []cirun.Report{r}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "1/2") {
		t.Fatal(b.String())
	}
	if got := receiptCounts(map[string]int{"b": 1, "a": 2}); got != "a=2, b=1" {
		t.Fatal(got)
	}
}

func TestReceiptTablesExposeUnverifiedWithoutChangingStatus(t *testing.T) {
	run := cirun.Report{ID: "abc", Profile: "commit", Status: "failed", Steps: []cirun.StepReport{
		{Name: "check", Status: "failed", UnverifiedExitCode: 4},
		{Name: "other", Status: "timed_out"},
	}}
	selection := cirun.HistorySelection{Runs: []cirun.Report{run}}
	var out bytes.Buffer
	check := func(err error, want string) {
		t.Helper()
		got := strings.Join(strings.Fields(out.String()), " ")
		if err != nil || !strings.Contains(got, want) {
			t.Fatalf("want %q, got %q, err=%v", want, got, err)
		}
		out.Reset()
	}
	check(printHistoryTable(&out, selection), "failed 1 - 0/2 abc")
	check(printDetail(&out, describeRun(run)), "check failed (unverified exit 4)")
	const counts = "Recorded unverified steps 1 across 1 runs · other failed or timed-out steps 1"
	check(printTimingStats(&out, cirun.DescribeTimings(selection)), counts)
	check(printHistorySummary(&out, selection.Summary(time.Now())), counts)
}

func TestCIStatsDurationGoal(t *testing.T) {
	for _, arg := range []string{"0s", "-1s", "invalid"} {
		cmd := ciQueryCommand(true, func(string) ([]cirun.Report, error) { t.Fatal("read invalid goal"); return nil, nil })
		cmd.SetArgs([]string{"--target-duration", arg})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		if cmd.Execute() == nil {
			t.Fatalf("accepted %s", arg)
		}
	}
	var out bytes.Buffer
	stats := cirun.TimingStats{Goal: &cirun.DurationGoal{Target: "30s", Samples: 3, Exceeded: 1},
		Native: cirun.StageAnalysis{Ranking: []cirun.StageCost{{Name: "test", Parent: "compile\nchild", Total: "3s"}}}}
	if err := printTimingStats(&out, stats); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "1 of 3") || !strings.Contains(out.String(), "compile?child") {
		t.Fatal(out.String())
	}
}
