package output

import (
	"encoding/json"
	"testing"
)

func TestAgentQueueListGroupsWithoutTreatingHeadsAsDuplicates(t *testing.T) {
	rows := []any{
		map[string]any{"top": "/one/repo", "rel_path": ".", "profile": "commit", "head": "a", "state": "pending", "last_drain_group": "focus", "review": map[string]any{"repository_local_id": "id1"}},
		map[string]any{"top": "/one/repo", "rel_path": ".", "profile": "commit", "head": "b", "state": "pending", "last_drain_group": "focus", "review": map[string]any{"repository_local_id": "id1", "relation": "ancestor"}},
		map[string]any{"top": "/two/repo", "rel_path": ".", "profile": "commit", "head": "c", "state": "running"},
	}
	result, ok := agentQueue(map[string]any{"requests": rows, "exit_code": json.Number("0")}, 1)
	if !ok {
		t.Fatal("queue list was not recognized")
	}
	doc := result.(map[string]any)
	if doc["requests"] != 3 || doc["omitted_groups"] != 1 {
		t.Fatalf("incorrect group accounting: %#v", doc)
	}
	group := doc["groups"].([]*agentQueueGroup)[0]
	if group.Count != 2 || group.DistinctHeads != 2 || group.Relations["ancestor"] != 1 {
		t.Fatalf("incorrect group: %#v", group)
	}
	if doc["last_drain_reasons"].(map[string]int)["focus"] != 2 {
		t.Fatalf("drain reasons were not counted: %#v", doc)
	}
}

func TestAgentQueuePruneRetainsDigestAndReportsOmissions(t *testing.T) {
	doc := map[string]any{"mode": "plan", "digest": "digest", "candidates": []any{"a", "b"}, "cancelled": []any{}, "excluded": map[string]any{"protected": json.Number("5")}, "exit_code": json.Number("0")}
	result, ok := agentQueue(doc, 1)
	if !ok {
		t.Fatal("prune was not recognized")
	}
	out := result.(map[string]any)
	if out["digest"] != "digest" || out["candidate_count"] != 2 || out["omitted_candidates"] != 1 || out["candidates"].([]any)[0] != "a" {
		t.Fatalf("prune lost its review information: %#v", out)
	}
}

func TestAgentQueueSummaryAndError(t *testing.T) {
	doc := map[string]any{"pending": json.Number("2"), "pending_age_buckets": map[string]any{"unknown": json.Number("2")}, "warnings": []any{"unknown_age"}, "exit_code": json.Number("0")}
	doc["current_host_gate"] = map[string]any{"status": "held", "reason": "load"}
	doc["pending_purposes"] = map[string]any{"required": json.Number("2")}
	doc["retained_flow"] = map[string]any{"last_hour": map[string]any{"passed": json.Number("1")}}
	doc["pending_history"] = map[string]any{"focus_hold_requests": json.Number("1")}
	doc["superseded_effective_results"] = map[string]any{"pass": json.Number("2")}
	result, ok := agentQueue(doc, 2)
	if !ok || result.(map[string]any)["warnings"].([]any)[0] != "unknown_age" {
		t.Fatalf("warnings missing: %#v", result)
	}
	out := result.(map[string]any)
	if effective, _ := out["superseded_effective_results"].(map[string]any); effective["pass"] != json.Number("2") {
		t.Fatalf("effective results missing: %#v", out)
	}
	if out["retained_flow"] == nil {
		t.Fatal("missing retained flow")
	}
	if out["pending_history"].(map[string]any)["focus_hold_requests"] != json.Number("1") || out["current_host_gate"].(map[string]any)["reason"] != "load" || out["pending_purposes"].(map[string]any)["required"] != json.Number("2") {
		t.Fatalf("host gate or purposes missing: %#v", out)
	}
	if _, ok := agentQueue(map[string]any{"error": "bad", "requests": []any{}, "exit_code": json.Number("1")}, 2); ok {
		t.Fatal("error must retain its complete document")
	}
}

func TestAgentQueuePreservesFullPathForUnidentifiedRepositories(t *testing.T) {
	rows := []any{
		map[string]any{"top": "/one/repo", "profile": "dev"},
		map[string]any{"top": "/two/repo", "profile": "dev"},
	}
	result, _ := agentQueue(map[string]any{"requests": rows, "exit_code": json.Number("0")}, 0)
	groups := result.(map[string]any)["groups"].([]*agentQueueGroup)
	if len(groups) != 2 || groups[0].Top != "/one/repo" || groups[1].Top != "/two/repo" {
		t.Fatalf("distinct repositories were conflated: %#v", groups)
	}
}
