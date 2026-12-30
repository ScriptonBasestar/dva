//go:build darwin || linux

package cli

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

// The host request store ignores HOME on purpose, so the helper process points
// it at a fixture: this test never reads the real queue.
func TestAgentContractCIProcess(t *testing.T) {
	const storeEnv = "DVA_AGENT_CONTRACT_STORE"
	if os.Getenv("DVA_AGENT_CONTRACT_HELPER") != "" {
		requestStore = func() (cirun.RequestStore, error) {
			return cirun.RequestStore{Dir: os.Getenv(storeEnv)}, nil
		}
		os.Args = append([]string{"dva"}, os.Args[3:]...)
		Execute()
		os.Exit(0)
	}

	dir := t.TempDir()
	store := filepath.Join(dir, "requests")
	fixture := `version: '0.1.44'
ci:
  profiles:
    dev:
      timeout: 1m
      steps: [{name: smoke, run: "touch executed", environment: {TOKEN: fixture-secret}}]
`
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(code int, args ...string) map[string]json.RawMessage {
		t.Helper()
		doc, stderr, err := agentContractProcess(t, "TestAgentContractCIProcess", dir, []string{storeEnv + "=" + store}, args...)
		got := 0
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			got = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		if got != code || doc == nil {
			t.Fatalf("%v: exit %d, want %d: doc=%v stderr=%q", args, got, code, doc, stderr)
		}
		return doc
	}
	expect := func(doc map[string]json.RawMessage, want map[string]string) {
		t.Helper()
		for key, value := range want {
			if string(doc[key]) != value {
				t.Fatalf("%s = %s, want %s", key, doc[key], value)
			}
		}
	}

	for _, flags := range [][]string{{"--llm"}, {"--summary", "--compact", "--max-rows", "1"}, {"--json", "--summary"}} {
		doc := run(0, append([]string{"ci", "stats", "--root", dir}, flags...)...)
		expect(doc, map[string]string{"schema": `"dva-ci-stats-summary/1"`, "full_output": `"--json"`})
		if doc["observed_groups"] != nil {
			t.Fatal("summary expanded full groups")
		}
	}
	expect(run(0, "ci", "stats", "--root", dir, "--json"), map[string]string{"schema": `"dva-ci-stats/1"`})
	projected := run(0, "ci", "stats", "--root", dir, "--fields", "selected,duration_goal", "--llm")
	if len(projected) != 2 || string(projected["duration_goal"]) != "null" || string(projected["selected"]) != "0" {
		t.Fatal(projected)
	}
	expect(run(0, "ci", "--list", "--json"), map[string]string{"schema": `"dva-ci-list/1"`})
	plan := run(0, "ci", "dev", "--plan", "--json")
	expect(plan, map[string]string{"schema": `"dva-ci-plan/1"`, "name": `"dev"`})
	if strings.Contains(string(plan["profile"]), "fixture-secret") || !strings.Contains(string(plan["profile"]), "[redacted]") {
		t.Fatal("full plan must retain redacted environment entries")
	}
	compact := run(0, "ci", "dev", "--plan", "--llm")
	expect(compact, map[string]string{"full_output": `"--json"`, "scope": `"full"`})
	if strings.Contains(string(compact["profile"]), "TOKEN") || !strings.Contains(string(compact["profile"]), "touch executed") {
		t.Fatal("compact plan must preserve the command and omit environment entries")
	}
	for _, args := range [][]string{
		{"ci", "dev", "--summary", "--full"},
		{"ci", "dev", "--pretty", "--compact"},
		{"ci", "dev", "--output", "yaml"},
	} {
		_, _, err := agentContractStreams(t, "TestAgentContractCIProcess", dir, nil, args...)
		if err == nil {
			t.Fatalf("invalid output options succeeded: %v", args)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "executed")); !os.IsNotExist(err) {
		t.Fatalf("plan executed a step: %v", err)
	}

	var rows []json.RawMessage
	if err := json.Unmarshal(run(0, "ci", "queue", "list", "--json")["requests"], &rows); err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("empty queue: %v, %v", rows, err)
	}

	// The one failure belongs to the smaller group, which the compact limit omits.
	receipts := filepath.Join(dir, "ci")
	if err := os.Mkdir(receipts, 0o700); err != nil {
		t.Fatal(err)
	}
	receiptID := strings.Repeat("1", 32)
	record := func(id, profile, state string) cirun.QueueRequestRecord {
		return cirun.QueueRequestRecord{Version: 1, ID: id, UID: os.Getuid(), Top: "/fixture", Root: "/fixture", RelPath: ".",
			Head: strings.Repeat("a", 40), Profile: profile, State: state}
	}
	const pendingID, failedID, cancelledID = "20261205T010203Z-00000001", "20261205T010203Z-00000003", "20261205T010203Z-00000004"
	failed := record(failedID, "full", cirun.RequestFail)
	failed.Attempts, failed.Receipt = 1, filepath.Join(receipts, receiptID+".json")
	for _, rec := range []cirun.QueueRequestRecord{
		record(pendingID, "commit", cirun.RequestPending), record("20261205T010203Z-00000002", "commit", cirun.RequestPending),
		failed, record(cancelledID, "commit", cirun.RequestCancelled),
	} {
		writeStoreRecord(t, store, rec)
	}
	data, err := json.Marshal(cirun.Report{ID: receiptID, Profile: failed.Profile, Status: "failed",
		Request: &cirun.RequestObservation{ID: failed.ID, Root: failed.Root, Head: failed.Head, Attempt: 1},
		Steps:   []cirun.StepReport{{Status: "failed"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(failed.Receipt, data, 0o600); err != nil {
		t.Fatal(err)
	}

	expect(run(0, "ci", "queue", "list", "--all", "--llm", "--max-rows", "1"), map[string]string{
		"requests": "4", "omitted_groups": "1", "full_output": `"--json"`, "states": `{"cancelled":1,"fail":1,"pending":2}`})

	// Reading succeeds whatever the outcome; only a verified receipt has a result.
	for id, state := range map[string]string{pendingID: "pending", failedID: "fail", cancelledID: "cancelled"} {
		expect(run(0, "ci", "queue", "show", id, "--json"), map[string]string{"request_id": `"` + id + `"`, "state": `"` + state + `"`})
	}
	expect(run(0, "ci", "queue", "result", failedID, "--json"), map[string]string{"outcome": `"failed"`, "attempt": "1"})
	for id, reason := range map[string]string{pendingID: "result_unavailable", cancelledID: "result_unavailable", testRequestID: "unknown_request"} {
		expect(run(2, "ci", "queue", "result", id, "--json"), map[string]string{"reason": `"` + reason + `"`, "exit_code": "2"})
	}
}

func TestCIListAndPlanOutputModes(t *testing.T) {
	dir := t.TempDir()
	fixture := "ci:\n  contract: standard\n"
	for _, profile := range []string{"dev", "commit", "integrate", "full"} {
		fixture += "  " + profile + ":\n    steps: [{name: smoke, run: 'true'}]\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		env, flags []string
		compact    bool
	}{
		{nil, nil, false},
		{[]string{"CI=true"}, nil, false},
		{[]string{"CODEX_THREAD_ID=fixture"}, nil, true},
		{[]string{"CLAUDECODE=1"}, nil, true},
		{[]string{"AI_AGENT=opencode"}, nil, true},
		{[]string{"AI_AGENT=unknown"}, nil, false},
		{[]string{"DVA_OUTPUT=llm"}, nil, true},
		{[]string{"CODEX_THREAD_ID=fixture", "DVA_OUTPUT="}, nil, false},
		{nil, []string{"--llm"}, true},
		{[]string{"CODEX_THREAD_ID=fixture"}, []string{"--llm=false"}, false},
		{[]string{"CODEX_THREAD_ID=fixture"}, []string{"--json"}, false},
		{[]string{"CLAUDECODE=1"}, []string{"--llm", "--json"}, false},
	} {
		args := append([]string{"ci", "--list"}, tc.flags...)
		doc, stderr, err := agentContractProcess(t, "TestAgentContractCIProcess", dir, tc.env, args...)
		if err != nil || len(doc["contract_revision"]) == 0 || len(doc["required_entrypoints"]) == 0 ||
			(doc["standard_definition"] == nil) != tc.compact || (string(doc["full_output"]) == `"--json"`) != tc.compact {
			t.Fatalf("env=%v args=%v: %v stderr=%q list=%s", tc.env, args, err, stderr, doc)
		}
		args = append([]string{"ci", "dev", "--plan"}, tc.flags...)
		plan, stderr, err := agentContractProcess(t, "TestAgentContractCIProcess", dir, tc.env, args...)
		if err != nil || len(plan["dispatch"]) == 0 || (string(plan["full_output"]) == `"--json"`) != tc.compact ||
			string(plan["entrypoint"]) != `"dev"` || (plan["name"] == nil) != tc.compact ||
			strings.Contains(string(plan["profile"]), `"environment"`) == tc.compact {
			t.Fatalf("env=%v args=%v: %v stderr=%q plan=%s", tc.env, args, err, stderr, plan)
		}
	}
}
