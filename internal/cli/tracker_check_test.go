package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/procgroup"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

const fakeTrackerToken = "synthetic-command-token-1"

// fakeTrackerConfig returns a config whose command adapter runs testdata/fake-tracker.sh, and
// the directory where the fake keeps its items.
func fakeTrackerConfig(t *testing.T, mode, rest string) (*config.Config, string) {
	t.Helper()
	if !procgroup.Supported {
		t.Skip("the fake tracker is a POSIX shell script")
	}
	script, err := filepath.Abs(filepath.Join("testdata", "fake-tracker.sh"))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_FAKE_TRACKER_TOKEN", fakeTrackerToken)
	t.Setenv("DVA_FAKE_TRACKER_PROJECT", "sample")
	t.Setenv("DVA_FAKE_TRACKER_UNLISTED", "unlisted")
	dir, state := t.TempDir(), t.TempDir()
	timeout := "10s"
	if mode == "hang" {
		timeout = "1s"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "tracker:\n  project_key: sample-api\n  provider: command\n  command:\n"+
		"    env: [DVA_FAKE_TRACKER_PROJECT]\n    secret_env: [DVA_FAKE_TRACKER_TOKEN]\n    timeout: %s\n", timeout)
	for _, operation := range []string{"check", "find", "create", "comment", "reopen", "status"} {
		if mode == "lagged-without-status" && operation == "status" {
			continue
		}
		id := ""
		if slices.Contains([]string{"comment", "reopen", "status"}, operation) {
			id = `, "{id}"`
		}
		fmt.Fprintf(&b, "    %s: [/bin/sh, %q, %s, %q, %s, \"{fingerprint}\"%s]\n",
			operation, script, strings.TrimSuffix(mode, "-without-status"), state, operation, id)
	}
	b.WriteString(rest)
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return c, state
}

func runTrackerCheck(t *testing.T, c *config.Config, asJSON bool) (string, error) {
	t.Helper()
	withEnvPolicyGlobals(t, c, asJSON)
	var err error
	out := captureStdout(t, func() { err = checkTracker(trackerCheckCmd, c) })
	return out, err
}

func readFake(t *testing.T, state, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(state, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestTrackerCheckPasses(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	out, err := runTrackerCheck(t, c, true)
	if err != nil {
		t.Fatal(err)
	}
	var report trackerCheckReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if report.Principal != "fake-user" || report.FindStates != "all" || report.FindConsistency != "immediate" || !report.Status {
		t.Errorf("report = %+v", report)
	}
	if calls := readFake(t, state, "calls"); calls != "check\n" {
		t.Errorf("calls = %q, want only check", calls)
	}
	var names []string
	for line := range strings.Lines(readFake(t, state, "env")) {
		name, _, _ := strings.Cut(line, "=")
		// The shell adds these itself.
		if !slices.Contains([]string{"PWD", "OLDPWD", "SHLVL", "_"}, name) {
			names = append(names, name)
		}
	}
	for _, name := range names {
		if !slices.Contains([]string{"PATH", "HOME", "LANG", "DVA_FAKE_TRACKER_PROJECT", "DVA_FAKE_TRACKER_TOKEN"}, name) {
			t.Errorf("the child received %s", name)
		}
	}
	if !slices.Contains(names, "DVA_FAKE_TRACKER_TOKEN") || !slices.Contains(names, "DVA_FAKE_TRACKER_PROJECT") {
		t.Errorf("declared variables are missing: %v", names)
	}
}

func TestTrackerCheckFailures(t *testing.T) {
	for mode, want := range map[string]string{
		"auth":                  "auth: the command failed: token [redacted] refused",
		"unknown-kind":          "protocol: the command failed with an unknown error kind",
		"crash":                 "crashed with [redacted]",
		"garbage":               "protocol: stdout is not one",
		"trailing":              "protocol: stdout is not one",
		"wrong-protocol":        "protocol: the response does not declare protocol",
		"no-items":              "protocol: the response has no check object",
		"flood":                 "protocol: the command wrote more than 1 MiB",
		"hang":                  "unavailable: no answer within 1s",
		"open-only":             "protocol: check must declare find_states: all",
		"lagged-without-status": "protocol: find_consistency: lagged needs a status operation",
	} {
		t.Run(mode, func(t *testing.T) {
			c, _ := fakeTrackerConfig(t, mode, "")
			out, err := runTrackerCheck(t, c, false)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want %q", err, want)
			}
			if out != "" || strings.Contains(err.Error(), fakeTrackerToken) {
				t.Errorf("stdout = %q, error = %v", out, err)
			}
		})
	}
}

func TestTrackerCheckRedactsPrincipal(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "leak-principal", "")
	out, err := runTrackerCheck(t, c, false)
	if err != nil || strings.Contains(out, fakeTrackerToken) || !strings.Contains(out, "principal: user-[redacted]") {
		t.Errorf("error = %v, stdout:\n%s", err, out)
	}
}

func TestTrackerCheckNeedsTokenAndBlock(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	t.Setenv("DVA_FAKE_TRACKER_TOKEN", "")
	_, err := runTrackerCheck(t, c, false)
	if err == nil || !strings.Contains(err.Error(), "auth: the environment variable DVA_FAKE_TRACKER_TOKEN") {
		t.Errorf("error = %v", err)
	}
	if fileExists(filepath.Join(state, "calls")) {
		t.Error("the command ran without its token")
	}
	c.Tracker = nil
	if _, err := runTrackerCheck(t, c, false); err == nil || !strings.Contains(err.Error(), "tracker not configured") {
		t.Errorf("error = %v", err)
	}
	// The config names a server that fails the test when it is contacted.
	gitlab := trackerTestConfig(t, "", "")
	t.Setenv("DVA_TEST_TRACKER_TOKEN", "")
	if _, err := runTrackerCheck(t, gitlab, false); err == nil || !strings.Contains(err.Error(), "auth: the environment variable DVA_TEST_TRACKER_TOKEN (tracker.gitlab.token_env)") {
		t.Errorf("error = %v", err)
	}
}

// sendFake sends the same problem runs times and returns the last result.
func sendFake(t *testing.T, c *config.Config, runs int) tracker.Result {
	t.Helper()
	problem := tracker.Problem{Source: tracker.SourceCI, Status: "failed", Profile: "full", Step: "unit", Message: "exit status 2"}
	var results []tracker.Result
	for range runs {
		report := prepareTrackerReport(c, tracker.Options{}, collectTrackerSecrets(c), []string{c.FileDir()}, []tracker.Problem{problem, problem})
		results, _ = report.send(t.Context())
		if len(results) != 1 {
			t.Fatalf("results = %+v", results)
		}
	}
	return results[0]
}

func TestTrackerSendThroughTheCommandAdapter(t *testing.T) {
	const reopen = "  dedupe: {on_closed: reopen}\n"
	for name, test := range map[string]struct {
		mode, rest string
		closed     bool // item 1 exists and is closed
		runs       int
		outcome    tracker.Outcome
		id, calls  string
		warning    string
	}{
		"create":        {"ok", "", false, 1, tracker.OutcomeCreated, "1", "check find create find", ""},
		"lagged":        {"lagged", "", false, 1, tracker.OutcomeCreated, "1", "check find create status", ""},
		"comment":       {"ok", "", false, 2, tracker.OutcomeCommented, "1", "check find create find check find comment", ""},
		"closed, new":   {"ok", "", true, 1, tracker.OutcomeCreated, "2", "check find create find", ""},
		"reopen":        {"ok", reopen, true, 1, tracker.OutcomeReopened, "1", "check find reopen comment", ""},
		"hidden closed": {"hide-closed", "", true, 1, tracker.OutcomeCreated, "2", "check find create create find", "find omitted closed item 1"},
		"unclear":       {"create-fails", "", false, 1, tracker.OutcomeCreated, "1", "check find create find", "an open item was found afterwards"},
		"unlabelled":    {"unlabelled", "", false, 1, tracker.OutcomeError, "1", "check find create find", ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, state := fakeTrackerConfig(t, test.mode, test.rest)
			if test.closed {
				if err := os.WriteFile(filepath.Join(state, "1"), []byte("closed"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			result := sendFake(t, c, test.runs)
			if result.Outcome != test.outcome || result.ID != test.id || result.URL != "https://tracker.example/items/"+test.id {
				t.Errorf("result = %+v (%v)", result, result.Err)
			}
			if warnings := strings.Join(result.Warnings, "\n"); !strings.Contains(warnings, test.warning) || test.warning == "" && warnings != "" {
				t.Errorf("warnings = %q, want %q", warnings, test.warning)
			}
			if calls := strings.Join(strings.Fields(readFake(t, state, "calls")), " "); calls != test.calls {
				t.Errorf("calls = %q, want %q", calls, test.calls)
			}
		})
	}
}

func TestTrackerSendPassesTextOnStdin(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	sendFake(t, c, 1)
	var request map[string]any
	if err := json.Unmarshal([]byte(readFake(t, state, "stdin-create")), &request); err != nil {
		t.Fatal(err)
	}
	if request["title"] != "[dva] sample-api ci full unit: failed" || request["id"] != nil ||
		!strings.HasSuffix(request["idempotency_key"].(string), ":0") {
		t.Errorf("request = %v", request)
	}
}

func TestTrackerSendFailsWithoutSending(t *testing.T) {
	c, state := fakeTrackerConfig(t, "auth", "")
	result := sendFake(t, c, 1)
	if result.Outcome != tracker.OutcomeError || result.Err.Kind != tracker.KindAuth {
		t.Errorf("result = %+v", result)
	}
	if calls := readFake(t, state, "calls"); calls != "check\n" {
		t.Errorf("calls = %q", calls)
	}
}

func TestTrackerSendSkipsItemsOverTheLimit(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "ok", "  limits: {max_items_per_run: 1}\n")
	problems := []tracker.Problem{
		{Source: tracker.SourceDoctor, Status: "failed", Check: "one"},
		{Source: tracker.SourceDoctor, Status: "failed", Check: "two"},
	}
	results, check := prepareTrackerReport(c, tracker.Options{}, collectTrackerSecrets(c), nil, problems).send(t.Context())
	if len(results) != 2 || results[0].Outcome != tracker.OutcomeCreated || results[1].Outcome != trackerResultLimit {
		t.Errorf("results = %+v", results)
	}
	if !check.HasStatus || check.FindStates == "" {
		t.Errorf("check = %+v", check)
	}
}

func TestTrackerCheckWithholdsChildTextWhenSecretsAreIncomplete(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "crash", "env_file:\n  - {path: absent.env, required: true}\n")
	_, err := runTrackerCheck(t, c, false)
	if err == nil || !strings.Contains(err.Error(), tracker.Withheld) || strings.Contains(err.Error(), "crashed with") {
		t.Errorf("error = %v", err)
	}
}
