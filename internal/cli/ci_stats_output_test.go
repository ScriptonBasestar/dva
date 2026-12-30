package cli

import (
	"encoding/json"
	"fmt"
	"github.com/ScriptonBasestar/dva/internal/cirun"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestStatsSummaryIsBoundedAndCountsWholeSelection(t *testing.T) {
	var selection cirun.HistorySelection
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("%032x", i)
		start := time.Unix(int64(i), 0)
		end := start.Add(time.Second)
		duration := "1s"
		r := cirun.Report{ID: id, Root: "/repo", Profile: "commit", Status: "succeeded", Duration: time.Minute, StartedAt: start, FinishedAt: start.Add(time.Minute),
			Provenance:    &cirun.ReceiptProvenance{ProfileSHA256: strings.Repeat("a", 64)},
			Observability: &cirun.Observability{OS: "linux", Arch: "arm64", Host: id, ExecutorRevision: "abc", CacheCondition: "unknown"},
			Steps:         []cirun.StepReport{{Name: "test", Status: "succeeded", StartedAt: start, FinishedAt: end, Duration: time.Second}},
			NativeStages:  &cirun.NativeStageObservation{CollectionStatus: "available", Stages: []cirun.NativeStageSummary{{ParentStep: "test", StageName: "step" + id, InvocationID: id, Status: "succeeded", StartedAt: &start, FinishedAt: &end, DurationText: &duration}}}}
		selection.Runs = append(selection.Runs, r)
	}
	selection.Runs = append(selection.Runs, cirun.Report{Status: "failed", Steps: []cirun.StepReport{{Status: "failed", UnverifiedExitCode: 4}}})
	goal := 30 * time.Second
	full := cirun.DescribeTimingsWithGoal(selection, goal)
	view := statsView(selection, goal, "", true, 3)
	native := view["native_stage_costs"].(map[string]any)
	if len(full.Native.Ranking) != 100 || !reflect.DeepEqual(native["ranking"], full.Native.Ranking[:3]) || native["omitted_ranking"] != 97 || !reflect.DeepEqual(view["duration_goal"], full.Goal) || full.Goal.Exceeded != 100 || view["verification"] != full.Verification || full.Verification.UnverifiedSteps != 1 || view["omitted"].(map[string]int)["observed_groups"] != len(full.Groups) {
		t.Fatalf("bad summary: %v", view)
	}
	raw, err := json.Marshal(view)
	if err != nil || len(raw) > 2000 || strings.Contains(string(raw), "step_resources") {
		t.Fatalf("unbounded: %d %v", len(raw), err)
	}
	fields := statsView(selection, goal, "status_counts,duration_goal", true, 1)
	if len(fields) != 2 || !reflect.DeepEqual(fields["status_counts"], full.Status) || !reflect.DeepEqual(fields["duration_goal"], full.Goal) {
		t.Fatal(fields)
	}
}

func TestStatsFieldsRejectedBeforeRead(t *testing.T) {
	for _, v := range []string{"", "x", "duration_goal,", "status_counts,status_counts", "status_counts.foo", "selected|length"} {
		cmd := ciQueryCommand(true, func(string) ([]cirun.Report, error) { t.Fatal("read before validation"); return nil, nil })
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs([]string{"--fields", v})
		if cmd.Execute() == nil {
			t.Fatalf("accepted %q", v)
		}
	}
}
