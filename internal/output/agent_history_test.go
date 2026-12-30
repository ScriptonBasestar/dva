package output

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReceiptSummaryBoundsNestedDetails(t *testing.T) {
	step := map[string]any{"name": "slow", "status": "failed", "unverified_exit_code": 4}
	run := map[string]any{"id": "id", "status": "failed", "steps": []any{step, step}, "observability": map[string]any{"host": "hidden"}, "native_stages": map[string]any{"stages": []any{step, step}}}
	for cmd, doc := range map[string]map[string]any{
		"history": {"runs": []any{run, run}, "observations": []any{"hidden", "hidden"}},
		"compare": {"before": run, "after": run, "changes": []any{step, step}},
		"show":    run,
	} {
		raw, err := marshalAgent(doc, "dva ci "+cmd, 1)
		if err != nil || strings.Contains(string(raw), "hidden") || !strings.Contains(string(raw), `"display_omitted_steps":1`) || !strings.Contains(string(raw), `"stage_status_counts":{"failed":2}`) {
			t.Fatalf("%s %s %v", cmd, raw, err)
		}
		if cmd == "history" && (!strings.Contains(string(raw), `"unverified_steps":4`) || !strings.Contains(string(raw), `"status_counts":{"failed":2}`)) {
			t.Fatal(string(raw))
		}
	}
	raw, err := marshalAgent(json.RawMessage(`{"verification":{"unverified_runs":3},"current_longest_steps":[{},{}],"request_runs":{"a":["hidden"]},"conditions":[{},{}]}`), "dva ci history", 1)
	if err != nil || strings.Contains(string(raw), "hidden") || !strings.Contains(string(raw), `"unverified_runs":3`) || !strings.Contains(string(raw), `"current_longest_steps":1`) {
		t.Fatalf("%s %v", raw, err)
	}
}

func TestTimingRankDoesNotClaimCompleteStepCounts(t *testing.T) {
	// The sixth, shorter, unverified failure is outside the source top five.
	ranking := make([]any, 5)
	for i := range ranking {
		ranking[i] = map[string]any{"status": "succeeded"}
	}
	row := map[string]any{"run_id": "a", "status": "failed", "steps": ranking}
	doc := map[string]any{"verification": map[string]int{"unverified_steps": 1}, "current_longest_steps": []any{row}}
	compactReceipts(doc, 2)
	if row["unverified_steps"] != nil || row["step_status_counts"] != nil || row["display_omitted_steps"] != 3 || len(row["steps"].([]any)) != 2 || doc["verification"].(map[string]int)["unverified_steps"] != 1 {
		t.Fatal(doc)
	}
}
