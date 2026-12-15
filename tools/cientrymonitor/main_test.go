package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestObservationLifecycle(t *testing.T) {
	data := []byte(`{"valid":true,"warnings":[{"category":"ci_entrypoint","message":"PRIVATE","fields":{"source":"interaction","name":"ci-step"}},{"category":"ci_entrypoint","fields":{"source":"interaction","name":"ci-step"}}]}`)
	current, ok := warnings(data)
	if !ok || len(current) != 1 {
		t.Fatal("duplicate or missing candidate")
	}
	var prior []finding
	for i, status := range []string{"new", "repeat", "unobserved", "resolved-candidate"} {
		r := report{Observed: i != 2, At: time.Unix(int64(i+1), 0)}
		if i == 3 {
			current = nil
		}
		if err := reconcile(&r, prior, current, map[string]string{"interaction/ci-step": "ISSUE-793"}); err != nil {
			t.Fatal(err)
		}
		if len(r.Findings) != 1 || r.Findings[0].Status != status || r.Findings[0].Issue != "ISSUE-793" || r.Findings[0].Count != min(i+1, 2) {
			t.Fatalf("%+v", r)
		}
		prior = r.Findings
	}
	for _, bad := range []string{`{}`, `{"valid":true}`, `{"valid":false,"warnings":[]}`, `{"valid":true,"warnings":[{"category":"ci_entrypoint"}]}`} {
		if _, ok := warnings([]byte(bad)); ok {
			t.Fatal("accepted incomplete observation")
		}
	}
}

func TestResolutionRequiresDisposition(t *testing.T) {
	now := time.Now().UTC()
	id := "interaction/ci-step"
	old := finding{Source: "interaction", Name: "ci-step", First: now, Last: now, Count: 2, Status: "resolved-candidate", Issue: "ISSUE-793"}
	prior := []finding{old}
	for _, tc := range []struct{ observed, present, closeable bool }{
		{true, false, true}, {false, false, false}, {true, true, false},
	} {
		r := report{At: now, Observed: tc.observed}
		current := map[string]finding{}
		if tc.present {
			current[id] = finding{Source: old.Source, Name: old.Name}
		}
		if err := reconcile(&r, prior, current, nil); err != nil || len(r.Findings) != 1 || r.Findings[0].Issue != old.Issue {
			t.Fatalf("lost history: %+v %v", r, err)
		}
		if tc.present && (r.Findings[0].Status != "repeat" || r.Findings[0].Count != 3) {
			t.Fatal("recurrence counted as new")
		}
		if err := closeFinding(&r, prior, id); (err == nil) != tc.closeable || (len(r.Findings) == 0) != tc.closeable {
			t.Fatalf("unexpected closure: %+v %v", tc, err)
		}
	}
}

func TestLocalLogRedaction(t *testing.T) {
	input := `{"ts":"2026-12-15T02:00:00Z","reason":"wrapper-unknown","target":"PRIVATE"}
{"ts":"2026-12-15T01:00:00Z","reason":"ci-entrypoint","message":"PRIVATE"}
{"ts":"2026-12-15T03:00:00Z","reason":"PRIVATE"}`
	g := events(strings.NewReader(input))
	data, err := json.Marshal(g)
	if err != nil || !g.Observed || g.Counts["ci-entrypoint"] != 1 || g.Counts["wrapper-unknown"] != 1 || g.From.Hour() != 1 || g.To.Hour() != 3 || strings.Contains(string(data), "PRIVATE") {
		t.Fatalf("invalid summary: %s", data)
	}
	for _, bad := range []string{"", input + "\n{", "{}"} {
		if events(strings.NewReader(bad)).Observed {
			t.Fatal("incomplete log reported as observed")
		}
	}
}
