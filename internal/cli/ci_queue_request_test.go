//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
)

const testRequestID = "20261205T010203Z-0123abcd"

// stubQueue replaces the request store and the intake for one test, records
// the intake requests it saw, and selects JSON output.
func stubQueue(t *testing.T, store func() (cirun.RequestStore, error), result cirun.IntakeResult) *[]cirun.IntakeRequest {
	t.Helper()
	oldStore, oldSubmit, oldJSON := requestStore, submitQueueRequest, jsonOutput
	t.Cleanup(func() { requestStore, submitQueueRequest, jsonOutput = oldStore, oldSubmit, oldJSON })
	t.Cleanup(output.ResetStdoutDocument)
	jsonOutput = true
	if store == nil {
		dir := filepath.Join(t.TempDir(), "requests")
		store = func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }
	}
	requestStore = store
	var seen []cirun.IntakeRequest
	submitQueueRequest = func(_ context.Context, _ cirun.RequestStore, in cirun.IntakeRequest) (cirun.IntakeResult, error) {
		seen = append(seen, in)
		return result, nil
	}
	return &seen
}

func exitCodeOf(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	exit, ok := errors.AsType[*requestExit](err)
	if !ok {
		t.Fatalf("error %v is not a requestExit", err)
	}
	return exit.code
}

func decodeDocument(t *testing.T, data string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(data), &doc); err != nil {
		t.Fatalf("output %q is not one JSON document: %v", data, err)
	}
	return doc
}

func TestRunQueueIntakeDocumentAndExit(t *testing.T) {
	pending := &cirun.QueueRequestRecord{ID: testRequestID, State: cirun.RequestPending}
	failed := &cirun.QueueRequestRecord{ID: testRequestID, State: cirun.RequestFail, Receipt: "/receipts/r.json"}
	for _, tc := range []struct {
		name   string
		args   []string
		result cirun.IntakeResult
		code   int
		want   map[string]any
	}{
		{"recorded", []string{"--queue"}, cirun.IntakeResult{Intake: cirun.IntakeRecorded, Record: pending, State: cirun.RequestPending}, 0,
			map[string]any{"request_id": testRequestID, "intake": "recorded", "state": "pending", "exit_code": 0.0}},
		{"pending warning", []string{"--queue"}, cirun.IntakeResult{Intake: cirun.IntakeRecorded, Record: pending, State: cirun.RequestPending, Warnings: []string{cirun.IntakeWarningPendingReviewIncomplete}, Detail: "request recorded; pending review incomplete: failure"}, 0,
			map[string]any{"detail": "request recorded; pending review incomplete: failure", "state": "pending", "exit_code": 0.0}},
		{"interrupt warning", []string{"--queue"}, cirun.IntakeResult{Intake: cirun.IntakeRecorded, Record: pending, State: cirun.RequestPending, Warnings: []string{cirun.IntakeWarningInterruptionIncomplete}, Detail: "request recorded; interruption incomplete: failure"}, 0,
			map[string]any{"detail": "request recorded; interruption incomplete: failure", "state": "pending", "exit_code": 0.0}},
		{"finished fail", []string{"--queue", "--head", strings.Repeat("b", 40)}, cirun.IntakeResult{Intake: cirun.IntakeFinished, Record: failed, State: cirun.RequestFail, ExitCode: 1}, 1,
			map[string]any{"request_id": testRequestID, "intake": "finished", "state": "fail", "receipt": "/receipts/r.json", "exit_code": 1.0}},
		{"rerun limit", []string{"--queue", "--rerun"}, cirun.IntakeResult{Intake: cirun.IntakeFinished, Record: failed, State: cirun.RequestFail, Reason: cirun.ReasonRerunLimit, ExitCode: 1}, 1,
			map[string]any{"reason": "rerun_limit", "state": "fail", "exit_code": 1.0}},
		{"rejected", []string{"--queue"}, cirun.IntakeResult{State: cirun.RequestRejected, Reason: cirun.ReasonDirtyWorktree, Detail: "dirty", ExitCode: 2}, 2,
			map[string]any{"state": "rejected", "reason": "dirty_worktree", "detail": "dirty", "exit_code": 2.0}},
		{"ignored input", []string{"--queue"}, cirun.IntakeResult{State: cirun.RequestSkipped, Reason: cirun.ReasonIgnoredInput, Paths: []string{"dva.override.yml"}, ExitCode: 1}, 1,
			map[string]any{"state": "skipped", "reason": "ignored_input", "exit_code": 1.0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen := stubQueue(t, nil, tc.result)
			cmd := queueFlags(t, tc.args...)
			cmd.SetContext(t.Context())
			var err error
			data := captureStdout(t, func() { err = runQueueIntake(cmd, []string{"full"}) })
			if got := exitCodeOf(t, err); got != tc.code {
				t.Fatalf("exit = %d (%v), want %d", got, err, tc.code)
			}
			doc := decodeDocument(t, data)
			if len(tc.result.Warnings) > 0 {
				got, ok := doc["warnings"].([]any)
				if !ok || len(got) != 1 || got[0] != tc.result.Warnings[0] {
					t.Fatalf("warnings = %#v", doc["warnings"])
				}
			} else if _, ok := doc["warnings"]; ok {
				t.Fatalf("unexpected warnings in %s", data)
			}
			for k, v := range tc.want {
				if doc[k] != v {
					t.Errorf("%s = %#v, want %#v in %s", k, doc[k], v, data)
				}
			}
			if len(*seen) != 1 {
				t.Fatalf("intake called %d times", len(*seen))
			}
			in := (*seen)[0]
			wd, _ := os.Getwd()
			headSet := cmd.Flags().Changed("head")
			wantPath := cirun.IntakePathCheckout
			if headSet {
				wantPath = cirun.IntakePathExplicitHead
			}
			if in.IntakePath != wantPath {
				t.Fatalf("intake path = %q, want %q", in.IntakePath, wantPath)
			}
			if in.Profile != "full" || in.Dir != wd || in.CheckDirty == headSet || in.Rerun != ciRerun || in.Head != ciHead {
				t.Fatalf("intake request = %+v", in)
			}
		})
	}
}

func TestRunQueueIntakeStoreUnavailableIsExit5(t *testing.T) {
	seen := stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{}, errors.New("no state dir") }, cirun.IntakeResult{})
	cmd := queueFlags(t, "--queue")
	cmd.SetContext(t.Context())
	var err error
	data := captureStdout(t, func() { err = runQueueIntake(cmd, nil) })
	if got := exitCodeOf(t, err); got != 5 {
		t.Fatalf("exit = %d, want 5", got)
	}
	if doc := decodeDocument(t, data); doc["reason"] != "store_error" || doc["state"] != "error" {
		t.Fatalf("document %s", data)
	}
	if len(*seen) != 0 {
		t.Fatal("the intake ran without a store")
	}
}

// clearChangedFlags marks every flag cmd sees, local and inherited, as not set
// for one test and restores the marks afterwards. Cobra keeps Changed on the
// shared command between runs, so an earlier test's `ci --wait` would
// otherwise turn this run into a wait instead of an intake.
func clearChangedFlags(t *testing.T, cmd *cobra.Command) {
	t.Helper()
	type mark struct {
		flag    *pflag.Flag
		changed bool
	}
	var marks []mark
	unset := func(f *pflag.Flag) {
		marks = append(marks, mark{f, f.Changed})
		f.Changed = false
	}
	cmd.Flags().VisitAll(unset)
	cmd.InheritedFlags().VisitAll(unset)
	t.Cleanup(func() {
		// Reverse order: a flag seen twice gets its first, original mark back.
		for _, m := range slices.Backward(marks) {
			m.flag.Changed = m.changed
		}
	})
}

// TestCIQueueIntakeSkipsSupervisor drives ciCmd: the intake starts no step,
// so DVA_CI_SUPERVISOR does not take the process.
func TestCIQueueIntakeSkipsSupervisor(t *testing.T) {
	t.Setenv("PIPECHAIN_BUILD_ID", "")
	queueFlags(t) // saves and clears the queue globals
	clearChangedFlags(t, ciCmd)
	seen := stubQueue(t, nil, cirun.IntakeResult{Intake: cirun.IntakeRecorded, Record: &cirun.QueueRequestRecord{ID: testRequestID, State: cirun.RequestPending}, State: cirun.RequestPending})
	oldReplace, oldCtx := replaceCIProcess, ciCmd.Context()
	t.Cleanup(func() { replaceCIProcess = oldReplace; ciCmd.SetContext(oldCtx) })
	replaceCIProcess = func([]string, []string) error {
		t.Fatal("the queue intake was handed to the supervisor")
		return nil
	}
	t.Setenv(ciSupervisorEnv, "/nonexistent/ci-supervisor")
	ciCmd.SetContext(t.Context())
	ciQueue = true
	var err error
	data := captureStdout(t, func() { err = ciCmd.RunE(ciCmd, []string{"full"}) })
	if err != nil {
		t.Fatal(err)
	}
	if doc := decodeDocument(t, data); doc["request_id"] != testRequestID || len(*seen) != 1 {
		t.Fatalf("document %s, intake calls %d", data, len(*seen))
	}
}

func TestPipechainStepCannotQueueAgain(t *testing.T) {
	for _, id := range []string{"local", "remote-build"} {
		t.Run(id, func(t *testing.T) {
			t.Setenv("PIPECHAIN_BUILD_ID", id)
			t.Setenv(ciSupervisorEnv, "invalid-path")
			seen := stubQueue(t, nil, cirun.IntakeResult{})
			for _, flags := range [][]string{{"--queue"}, {"--queue", "--wait", "1m"}} {
				cmd := queueFlags(t, flags...)
				err := ciCmd.RunE(cmd, []string{"full"})
				if err == nil || !strings.Contains(err.Error(), "PIPECHAIN_BUILD_ID") || len(*seen) != 0 {
					t.Fatalf("%v: err=%v, intake calls=%d", flags, err, len(*seen))
				}
			}
			drain, _, err := ciCmd.Find([]string{"queue", "drain"})
			if err != nil {
				t.Fatal(err)
			}
			if err := drain.RunE(drain, nil); err == nil || !strings.Contains(err.Error(), "PIPECHAIN_BUILD_ID") {
				t.Fatalf("drain: %v", err)
			}
		})
	}
}

func TestQueueHandoffQueuesTheWaitedCommit(t *testing.T) {
	head := strings.Repeat("c", 40)
	seen := stubQueue(t, nil, cirun.IntakeResult{Intake: cirun.IntakeRecorded, Record: &cirun.QueueRequestRecord{ID: testRequestID, State: cirun.RequestPending}, State: cirun.RequestPending})
	queueFlags(t, "--queue", "--wait", "1m")
	oldSub, oldFresh := ciSubproject, ciFresh
	t.Cleanup(func() { ciSubproject, ciFresh = oldSub, oldFresh })
	ciSubproject, ciFresh = "api", true
	cmd := &cobra.Command{Use: "ci"}
	waitErr := &cirun.QueueWaitError{Head: head, Gate: "load"}
	var err error
	data := captureStdout(t, func() { err = queueHandoff(t.Context(), cmd, "full", waitErr, func() error { return nil }) })
	if got := exitCodeOf(t, err); got != 1 || !errors.Is(err, cirun.ErrQueueWait) {
		t.Fatalf("handoff error = %v (exit %d), want exit 1 wrapping ErrQueueWait", err, got)
	}
	doc := decodeDocument(t, data)
	handoff, _ := doc["handoff"].(map[string]any)
	if doc["reason"] != queueWaitEnded || doc["exit_code"] != 1.0 || doc["detail"] == "" || handoff["request_id"] != testRequestID || handoff["intake"] != "recorded" {
		t.Fatalf("handoff document %s", data)
	}
	want := cirun.IntakeRequest{Profile: "full", Subproject: "api", Fresh: true, Head: head, CheckDirty: true, IntakePath: cirun.IntakePathWaitHandoff}
	if len(*seen) != 1 {
		t.Fatalf("intake calls %d", len(*seen))
	}
	got := (*seen)[0]
	got.Dir = ""
	if got != want {
		t.Fatalf("handoff request = %+v, want %+v", got, want)
	}

	// A refused handoff still ends the call with 1 and reports the refusal.
	output.ResetStdoutDocument()
	refused := stubQueue(t, nil, cirun.IntakeResult{State: cirun.RequestRejected, Reason: cirun.ReasonDirtyWorktree, ExitCode: 2})
	data = captureStdout(t, func() { err = queueHandoff(t.Context(), cmd, "full", waitErr, func() error { return nil }) })
	handoff, _ = decodeDocument(t, data)["handoff"].(map[string]any)
	if exitCodeOf(t, err) != 1 || handoff["reason"] != "dirty_worktree" || len(*refused) != 1 {
		t.Fatalf("refused handoff %s, err %v", data, err)
	}

	// Without the waited commit there is nothing to hand off.
	if err := queueHandoff(t.Context(), cmd, "full", cirun.ErrQueueWait, func() error { return nil }); err == nil || exitCodeOfOrZero(err) != 0 {
		t.Fatalf("handoff without a head = %v, want a plain error", err)
	}
}

func exitCodeOfOrZero(err error) int {
	if exit, ok := errors.AsType[*requestExit](err); ok {
		return exit.code
	}
	return 0
}

// writeStoreRecord writes rec into a private store directory the way the
// store keeps it: directory 0700, lock and record files 0600.
func writeStoreRecord(t *testing.T, dir string, rec cirun.QueueRequestRecord) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"lock": nil, rec.ID + ".json": data} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestQueueCancelDocumentAndRefusal(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "another-session")
	old := ciQueueCancelConfirmed
	t.Cleanup(func() { ciQueueCancelConfirmed = old })
	ciQueueCancelConfirmed = false
	dir := filepath.Join(t.TempDir(), "requests")
	stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }, cirun.IntakeResult{})
	writeStoreRecord(t, dir, cirun.QueueRequestRecord{
		Version: 1, ID: testRequestID, UID: os.Getuid(), State: cirun.RequestPending,
		RequestedAt: time.Now().UTC(),
	})
	cmd := &cobra.Command{Use: "queue"}
	var err error
	data := captureStdout(t, func() { err = runQueueCancel(cmd, testRequestID) })
	if exitCodeOf(t, err) != 2 || decodeDocument(t, data)["reason"] != "cancel_refused" {
		t.Fatalf("agent missing confirmation %s, %v", data, err)
	}
	output.ResetStdoutDocument()
	ciQueueCancelConfirmed = true
	data = captureStdout(t, func() { err = runQueueCancel(cmd, testRequestID) })
	doc := decodeDocument(t, data)
	if err != nil || doc["state"] != "cancelled" || doc["request_id"] != testRequestID || doc["exit_code"] != 0.0 {
		t.Fatalf("cancel %s, %v", data, err)
	}
	output.ResetStdoutDocument()
	data = captureStdout(t, func() { err = runQueueCancel(cmd, "../bad") })
	if exitCodeOf(t, err) != 2 || decodeDocument(t, data)["reason"] != "cancel_refused" {
		t.Fatalf("invalid id %s, %v", data, err)
	}
}

func TestQueueListAndShow(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "requests")
	stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }, cirun.IntakeResult{})
	cmd := &cobra.Command{Use: "queue"}

	var err error
	data := captureStdout(t, func() { err = runQueueList(cmd, false) })
	if err != nil {
		t.Fatal(err)
	}
	if doc := decodeDocument(t, data); doc["exit_code"] != 0.0 || len(doc["requests"].([]any)) != 0 {
		t.Fatalf("empty list %s", data)
	}
	if _, statErr := os.Lstat(dir); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("dva ci queue list created the store")
	}

	output.ResetStdoutDocument()
	data = captureStdout(t, func() { err = runQueueShow(cmd, testRequestID) })
	if exitCodeOf(t, err) != 2 || decodeDocument(t, data)["reason"] != "unknown_request" {
		t.Fatalf("show of an unknown request %s, err %v", data, err)
	}

	at := time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC)
	writeStoreRecord(t, dir, cirun.QueueRequestRecord{
		Version: 1, ID: testRequestID, Key: "k", Profile: "full", Head: strings.Repeat("a", 40), Top: "/r", RelPath: ".",
		RequestedAt: at, State: cirun.RequestFail, Attempts: 1, Receipt: "/receipts/r.json",
		DrainAttempts: []cirun.DrainAttempt{{At: at, Reason: "load_wait"}},
	})
	output.ResetStdoutDocument()
	data = captureStdout(t, func() { err = runQueueShow(cmd, testRequestID) })
	if err != nil {
		t.Fatalf("show of a failed request must exit 0: %v", err)
	}
	if doc := decodeDocument(t, data); doc["request_id"] != testRequestID || doc["state"] != "fail" || doc["receipt"] != "/receipts/r.json" || doc["exit_code"] != 0.0 {
		t.Fatalf("show %s", data)
	}

	output.ResetStdoutDocument()
	data = captureStdout(t, func() { err = runQueueList(cmd, false) })
	if err != nil || len(decodeDocument(t, data)["requests"].([]any)) != 0 {
		t.Fatalf("live list must omit the finished request: %s, %v", data, err)
	}
	output.ResetStdoutDocument()
	data = captureStdout(t, func() { err = runQueueList(cmd, true) })
	requests, _ := decodeDocument(t, data)["requests"].([]any)
	if err != nil || len(requests) != 1 || requests[0].(map[string]any)["last_drain_reason"] != "load_wait" {
		t.Fatalf("list --all %s, %v", data, err)
	}

	// An unreadable store is exit 5 for both queries.
	if err := os.Chmod(filepath.Join(dir, testRequestID+".json"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() error{
		"list": func() error { return runQueueList(cmd, true) },
		"show": func() error { return runQueueShow(cmd, testRequestID) },
	} {
		output.ResetStdoutDocument()
		data = captureStdout(t, func() { err = run() })
		if exitCodeOf(t, err) != 5 || decodeDocument(t, data)["reason"] != "store_error" {
			t.Errorf("%s of an unreadable store %s, err %v", name, data, err)
		}
	}
}

// list shows each request's own last drain attempt reason, in text and JSON,
// and show prints every attempt with its detail.
func TestQueueListShowsEachRequestsLastDrainReason(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "requests")
	stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }, cirun.IntakeResult{})
	cmd := &cobra.Command{Use: "queue"}
	at := time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC)
	ids := []string{"20261205T010203Z-0123abcd", "20261205T010204Z-0123abce", "20261205T010205Z-0123abcf"}
	last := []string{cirun.ReasonWorktreeRetained, cirun.ReasonFlightBusy, "5-minute load per CPU 1.1 is not below 0.25"}
	groups := []string{cirun.ReasonWorktreeRetained, cirun.ReasonFlightBusy, "load"}
	for i, id := range ids {
		writeStoreRecord(t, dir, cirun.QueueRequestRecord{
			Version: 1, ID: id, Key: "k" + id, Profile: "full", Head: strings.Repeat("a", 40), Top: "/r", RelPath: ".",
			RequestedAt: at.Add(time.Duration(i) * time.Second), State: cirun.RequestPending,
			DrainAttempts: []cirun.DrainAttempt{
				{At: at, Reason: "load_wait"},
				{At: at.Add(time.Minute), Reason: last[i], Detail: "why " + id},
			},
		})
	}

	jsonOutput = false
	var err error
	data := captureStdout(t, func() { err = runQueueList(cmd, false) })
	lines := strings.Split(strings.TrimSpace(data), "\n")
	if err != nil || len(lines) != len(ids) {
		t.Fatalf("list text %q, %v", data, err)
	}
	for i, line := range lines {
		if !strings.HasPrefix(line, ids[i]+" ") || !strings.HasSuffix(line, " last "+last[i]) {
			t.Errorf("list line %d = %q, want %s ... last %s", i, line, ids[i], last[i])
		}
	}
	data = captureStdout(t, func() { err = runQueueShow(cmd, ids[0]) })
	if err != nil || !strings.Contains(data, " load_wait\n") || !strings.Contains(data, " "+last[0]+": why "+ids[0]) {
		t.Fatalf("show text %q, %v", data, err)
	}

	jsonOutput = true
	output.ResetStdoutDocument()
	data = captureStdout(t, func() { err = runQueueList(cmd, false) })
	requests, _ := decodeDocument(t, data)["requests"].([]any)
	if err != nil || len(requests) != len(ids) {
		t.Fatalf("list %s, %v", data, err)
	}
	for i, r := range requests {
		if got := r.(map[string]any)["last_drain_group"]; got != groups[i] {
			t.Errorf("list entry %d group = %v, want %s", i, got, groups[i])
		}
		if entry := r.(map[string]any); entry["request_id"] != ids[i] || entry["last_drain_reason"] != last[i] {
			t.Errorf("list entry %d = %v, want %s last %s", i, entry, ids[i], last[i])
		}
	}
}
