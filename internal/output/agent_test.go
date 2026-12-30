package output

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestAgentDocuments(t *testing.T) {
	for _, tc := range []struct{ cmd, raw, want string }{
		{"dva ls", `{"b":{},"a":{}}`, `"names":["a"]`},
		{"dva manifest", `{"ci_profiles":{"a":{},"b":{}}}`, `"omitted":1`},
		{"dva ci queue drain", `{"candidates":[1,2],"exit_code":3}`, `"omitted":{"candidates":1}`},
		{"dva ci logs", `{"log":"one\ntwo\n","run_id":"id"}`, `"log":"two\n"`},
		{"dva ci", `{"id":"run","status":"failed","attestation":{},"steps":[{"name":"a","status":"succeeded"},{"name":"b","status":"failed","error":"fail"}]}`, `"error":"fail"`},
		{"dva version", `{"value":9007199254740993}`, `9007199254740993`},
		{"dva ls", `{"error":{"exit_code":1,"message":"bad"}}`, `"message":"bad"`},
	} {
		got, err := marshalAgent(json.RawMessage(tc.raw), tc.cmd, 1)
		if err != nil || !json.Valid(got) || !strings.Contains(string(got), tc.want) {
			t.Errorf("%s: %s, %v", tc.cmd, got, err)
		}
	}
}

func TestAgentPlanOnlyDropsExactDuplicates(t *testing.T) {
	for _, tc := range []struct {
		name, retained string
		duplicate      bool
	}{
		{"equal", `"entrypoint":"dev","dispatch":{"admission":{"priority":"interactive","class":"light"},"purpose":"feedback","execution_timeout":"1m"}`, true},
		{"different", `"entrypoint":"commit","dispatch":{"admission":{"class":"light","priority":"background"},"purpose":"verification","execution_timeout":"60s"}`, false},
		{"absent", `"dispatch":{"total_timeout":"1m"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const declared = `"name":"dev","profile":{"admission":{"class":"light","priority":"interactive"},"purpose":"feedback","timeout":"1m"}`
			raw := json.RawMessage(`{"schema":"dva-ci-plan/1",` + tc.retained + "," + declared + "}")
			got, err := marshalAgent(raw, "dva ci", 1)
			if err != nil {
				t.Fatal(err)
			}
			wantFields := declared
			if tc.duplicate {
				wantFields = `"profile":{}`
			}
			want := `{"schema":"dva-ci-plan/1","full_output":"--json",` + tc.retained + "," + wantFields + "}"
			var actual, expected any
			if json.Unmarshal(got, &actual) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(actual, expected) {
				t.Fatalf("unexpected compact plan: %s", got)
			}
		})
	}
}

func TestAgentPlanKeepsExecutionDetailsBeyondLimit(t *testing.T) {
	const raw = `{
		"schema":"dva-ci-plan/1","scope":"partial","selection":{"step":"verify"},
		"dispatch":{"execution_location":"queue","total_timeout":"5m"},
		"profile":{"queue_only":true,"admission":{"class":"heavy"},"steps":[
			{"name":"prepare","run":"prepare","environment":{"TOKEN":"[redacted]"},"depends_on":null,"timeout":"","workdir":""},
			{"name":"verify","run":"make test","timeout":"2m","workdir":"app","depends_on":["prepare"],
			 "condition":{"run":"changed"},"reuse":{"scope":"repository","max_age":"1h","inputs":["src"],"probes":["tool version"]}},
			{"name":"container","oci":{"argv":["check"],"environment":{"TOKEN":"[redacted]"}}}
		]}}`
	got, err := marshalAgent(json.RawMessage(raw), "dva ci", 1)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{
		"schema":"dva-ci-plan/1","scope":"partial","selection":{"step":"verify"},"full_output":"--json",
		"dispatch":{"execution_location":"queue","total_timeout":"5m"},
		"profile":{"queue_only":true,"admission":{"class":"heavy"},"steps":[
			{"name":"prepare","run":"prepare"},
			{"name":"verify","run":"make test","timeout":"2m","workdir":"app","depends_on":["prepare"],
			 "condition":{"run":"changed"},"reuse":{"scope":"repository","max_age":"1h","probes":["tool version"]}},
			{"name":"container","oci":{"argv":["check"]}}
		]}}`
	var actual, expected any
	if json.Unmarshal(got, &actual) != nil || json.Unmarshal([]byte(want), &expected) != nil || !reflect.DeepEqual(actual, expected) {
		t.Fatalf("unexpected compact plan: %s", got)
	}
}

func TestAgentReportPreservesSyntheticOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name     string
		statuses []string
		want     map[string]int
	}{
		{"success", []string{"succeeded"}, map[string]int{"succeeded": 1}},
		{"empty", nil, map[string]int{}},
		{"partial", []string{"succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "failed", "failed"}, map[string]int{"succeeded": 8, "failed": 2}},
		{"disconnect", []string{"succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "unknown", "unknown"}, map[string]int{"succeeded": 8, "unknown": 2}},
		{"truncated", []string{"succeeded", "succeeded", "succeeded", "succeeded", "succeeded", "failed"}, map[string]int{"succeeded": 5, "failed": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := make([]any, 0, len(tc.statuses))
			for _, status := range tc.statuses {
				steps = append(steps, map[string]any{"status": status})
			}
			input := map[string]any{
				"id": "run-1", "status": "reported", "attestation": map[string]any{}, "steps": steps,
			}
			b, err := marshalAgent(input, "dva ci", 5)
			if err != nil {
				t.Fatal(err)
			}
			var out struct {
				ID         string         `json:"id"`
				FullOutput string         `json:"full_output"`
				Counts     map[string]int `json:"step_counts"`
				Steps      []struct {
					Status string `json:"status"`
				} `json:"steps"`
			}
			if err := json.Unmarshal(b, &out); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(out.Counts, tc.want) || out.ID != "run-1" || out.FullOutput != "--json" {
				t.Fatalf("lost outcomes or result lookup: %+v", out)
			}
			if tc.name == "truncated" && (len(out.Steps) != 1 || out.Steps[0].Status != "failed") {
				t.Fatalf("failure after display limit was lost: %+v", out.Steps)
			}
		})
	}
}
