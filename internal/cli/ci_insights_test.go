package cli

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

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
