//go:build darwin || linux

package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
)

func TestQueueResultDocument(t *testing.T) {
	dir := t.TempDir()
	store := cirun.RequestStore{Dir: filepath.Join(dir, "requests")}
	stubQueue(t, func() (cirun.RequestStore, error) { return store, nil }, cirun.IntakeResult{})
	state := filepath.Join(dir, "ci")
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	run := strings.Repeat("1", 32)
	rec := cirun.QueueRequestRecord{Version: 1, ID: testRequestID, UID: os.Getuid(), Top: "/private-work", Root: "/private-work", RelPath: ".", Head: strings.Repeat("a", 40), Profile: "full", Attempts: 1, State: cirun.RequestPass, Receipt: filepath.Join(state, run+".json")}
	writeStoreRecord(t, store.Dir, rec)
	data, err := json.Marshal(cirun.Report{ID: run, Profile: rec.Profile, Status: "succeeded", Request: &cirun.RequestObservation{ID: rec.ID, Root: rec.Root, Head: rec.Head, Attempt: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(rec.Receipt, data, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := queueResultCommand()
	cmd.Flags().Bool("with-binding", false, "")
	read := func(show bool) map[string]any {
		t.Helper()
		output.ResetStdoutDocument()
		b := captureStdout(t, func() {
			if show {
				err = runQueueShow(cmd, rec.ID)
			} else {
				err = runQueueResult(cmd, rec.ID)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		return decodeDocument(t, b)
	}
	if _, ok := read(true)["binding"]; ok {
		t.Fatal("changed default show output")
	}
	if err = cmd.Flags().Set("with-binding", "true"); err != nil {
		t.Fatal(err)
	}
	binding := read(true)["binding"]
	got := read(false)
	if len(got) != 6 || got["version"] != 1.0 || got["request_id"] != rec.ID || got["binding"] != binding || binding == nil || got["outcome"] != "succeeded" || got["attempt_id"] != run || got["attempt"] != 1.0 {
		t.Fatalf("result: %v", got)
	}
	if err = cmd.Flags().Set("standard", "true"); err != nil {
		t.Fatal(err)
	}
	if got := read(false); len(got) != 6 || got["version"] != 3.0 || got["standard"] != nil {
		t.Fatalf("legacy standard result: %v", got)
	}
	gate := func(want string, code int) {
		t.Helper()
		check := queueResultCommand()
		if err := check.Flags().Set("require-standard-pass", want); err != nil {
			t.Fatal(err)
		}
		output.ResetStdoutDocument()
		b := captureStdout(t, func() { err = runQueueResult(check, rec.ID) })
		doc := decodeDocument(t, b)
		if code == 0 {
			if err != nil || doc["version"] != 3.0 || doc["binding"] != want {
				t.Fatalf("expected bound PASS: %s %v", b, err)
			}
		} else if exitCodeOf(t, err) != code || doc["reason"] != "standard_pass_required" {
			t.Fatalf("expected gate rejection: %s %v", b, err)
		}
	}
	gate(binding.(string), 2) // Legacy receipt.
	pass := true
	standard := cirun.Report{ID: run, Profile: rec.Profile, Status: "succeeded",
		Contract: "standard", ContractRevision: strings.Repeat("c", 40), Entrypoint: "full", Scope: "full", Satisfied: &pass,
		Request: &cirun.RequestObservation{ID: rec.ID, Root: rec.Root, Head: rec.Head, Attempt: 1},
		Steps:   []cirun.StepReport{{Status: "succeeded"}}}
	data, err = json.Marshal(standard)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(rec.Receipt, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := read(false); len(got) != 7 || got["version"] != 3.0 || got["standard"] == nil || got["attempt_id"] != run {
		t.Fatalf("standard result: %v", got)
	}
	gate(binding.(string), 2) // Old revision.
	standard.ContractRevision = config.StandardCIContractRevision
	for _, satisfied := range []bool{false, true} {
		pass = satisfied
		data, err = json.Marshal(standard)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(rec.Receipt, data, 0600); err != nil {
			t.Fatal(err)
		}
		if satisfied {
			gate(binding.(string), 0)
			gate("", 2)
			gate(strings.Repeat("0", 64), 2)
		} else {
			gate(binding.(string), 2)
		}
	}
	standard.Steps = append(standard.Steps, cirun.StepReport{Status: "failed"})
	data, err = json.Marshal(standard)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(rec.Receipt, data, 0600); err != nil {
		t.Fatal(err)
	}
	gate(binding.(string), 2) // Contradictory step and receipt statuses.
	if err = cmd.Flags().Set("standard", "false"); err != nil {
		t.Fatal(err)
	}
	rec.State = cirun.RequestFail
	writeStoreRecord(t, store.Dir, rec)
	failure := cirun.Report{ID: run, Profile: rec.Profile, Status: "failed", Request: &cirun.RequestObservation{ID: rec.ID, Root: rec.Root, Head: rec.Head, Attempt: 1},
		Steps: []cirun.StepReport{{Status: "failed", UnverifiedExitCode: 3}, {Status: "failed"}, {Status: "timed_out"}}}
	data, err = json.Marshal(failure)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(rec.Receipt, data, 0600); err != nil {
		t.Fatal(err)
	}
	if got := read(false); len(got) != 6 || got["outcome"] != "failed" {
		t.Fatalf("default: %v", got)
	}
	if err = cmd.Flags().Set("diagnostics", "true"); err != nil {
		t.Fatal(err)
	}
	if got := read(false); len(got) != 8 || got["version"] != 2.0 || got["outcome"] != "failed" || got["unverified_steps"] != 1.0 || got["other_failed_steps"] != 2.0 {
		t.Fatalf("diagnostics: %v", got)
	}
	rec.State = cirun.RequestPending
	writeStoreRecord(t, store.Dir, rec)
	for _, code := range []int{2, 5} {
		if code == 5 {
			requestStore = func() (cirun.RequestStore, error) { return cirun.RequestStore{}, errors.New("/private-work") }
		}
		output.ResetStdoutDocument()
		b := captureStdout(t, func() { err = runQueueResult(cmd, rec.ID) })
		if exitCodeOf(t, err) != code || len(decodeDocument(t, b)) != 2 || strings.Contains(b, "private-work") {
			t.Fatalf("error: %s %v", b, err)
		}
	}
}
