//go:build darwin || linux

package cirun

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func executorRequest(method, key string, input executorObject, handle string) executorObject {
	m := executorObject{"kind": "request", "method": method, "executor_id": "dva-ci", "contract_version": "1.0.0"}
	if method == "describe" {
		return m
	}
	m["operation"], m["target"] = "ci.queue", "local"
	if input != nil {
		m["input"] = input
	}
	if method != "validate" && method != "plan" {
		m["fence"], m["execution_id"], m["attempt_id"], m["idempotency_key"], m["correlation_id"] = int64(7), "run", "a-"+key, key, "origin"
	}
	if method == "start" {
		// Well formed, but never sufficient to authorize an effect.
		m["plan_ref"], m["plan_digest"], m["approval_ref"] = "unissued", strings.Repeat("0", 64), "none"
	}
	if handle != "" {
		m["handle"] = handle
	}
	return m
}

func (f intakeFixture) executorCall(t *testing.T, req executorObject, want string) executorObject {
	t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := executorDecode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	c := f.executorConfig("full")
	out, err := c.dispatch(t.Context(), f.store, parsed)
	if err != nil || out["kind"] != want && out["code"] != want {
		t.Fatalf("%v: got %v %v, want %s", req, out, err, want)
	}
	for k, v := range req {
		if k != "kind" && k != "input" && k != "handle" && k != "plan_ref" && k != "plan_digest" && k != "approval_ref" && out[k] != v {
			t.Fatalf("lost %s in %v", k, out)
		}
	}
	if out["approval_ref"] != nil || want != "planned" && (out["plan_ref"] != nil || out["plan_digest"] != nil) || out["input"] != nil || out["kind"] == "error" && out["handle"] != nil {
		t.Fatal(out)
	}
	return out
}

func finishExecutorRequest(t *testing.T, s RequestStore, id, state string, revision string) {
	t.Helper()
	dir := filepath.Join(filepath.Dir(s.Dir), "ci")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	lock, err := s.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseStoreLock(lock)
	rec, err := s.readRecord(id)
	if err != nil {
		t.Fatal(err)
	}
	runID := executorDigest(id)[:32]
	status := "failed"
	if state == RequestPass {
		status = "succeeded"
	}
	rec.State, rec.Attempts, rec.Receipt = state, 1, filepath.Join(dir, runID+".json")
	report := Report{ID: runID, Profile: rec.Profile, Status: status, Request: &RequestObservation{ID: id, Root: rec.Root, Head: rec.Head, Base: rec.Base, Attempt: 1}, Steps: []StepReport{{Status: status}}}
	if revision != "" {
		applyCIContractEvidence(&report, Options{Contract: config.StandardCIContract, Entrypoint: rec.Profile, Scope: "full"})
		report.ContractRevision = revision
		completeCIContractEvidence(&report)
	}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(rec.Receipt, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.writeRecord(rec); err != nil {
		t.Fatal(err)
	}
}

func TestExecutorQueueLifecycle(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	head := headOf(t, f.root)
	input := executorObject{"head": head}
	f.executorCall(t, executorRequest("describe", "", nil, ""), "manifest")
	f.executorCall(t, executorRequest("validate", "", input, ""), "validated")
	f.executorCall(t, executorRequest("validate", "", executorObject{"head": strings.Repeat("0", 40)}, ""), "invalid_input")
	if _, err := os.Stat(f.store.Dir); !os.IsNotExist(err) {
		t.Fatal("validation wrote state")
	}
	start := f.approvedStart(t, "full", "one", input)
	accepted := f.executorCall(t, start, "progress")
	id := strField(accepted, "handle")
	if accepted["status"] != "accepted" || !ValidRequestID(id) {
		t.Fatal(accepted)
	}
	for _, req := range []executorObject{start, executorRequest("recover", "one", nil, ""), executorRequest("inspect", "one", nil, id), f.approvedStart(t, "full", "join", input)} {
		if f.executorCall(t, req, "progress")["handle"] != id {
			t.Fatal("lost or duplicate request")
		}
	}
	rec, err := f.store.Get(id)
	if err != nil || rec.LiveJoins == nil || *rec.LiveJoins != 1 {
		t.Fatalf("unexpected joins %v %v", rec, err)
	}
	f.executorCall(t, executorRequest("start", "one", executorObject{"head": head, "base": head}, ""), "conflict")
	stale := f.approvedStart(t, "full", "two", input)
	stale["fence"] = int64(6)
	f.executorCall(t, stale, "stale_fence")
	f.executorCall(t, executorRequest("result", "two", nil, id), "not_found")
	finishExecutorRequest(t, f.store, id, RequestFail, "")
	failure := f.executorCall(t, executorRequest("result", "one", nil, id), "receipt")
	if failure["status"] != "failed" || failure["outcome"] == "complete" {
		t.Fatal(failure)
	}
	retry := executorObject{"head": head, "rerun_of": id}
	f.executorCall(t, executorRequest("validate", "", retry, ""), "validated")
	// Approve the losing retry while it is still allowed, so that only the
	// re-run guard can refuse it below.
	approval := f.executorConfig("full").Path + ".approval"
	third := f.approvedStart(t, "full", "three", retry)
	granted, err := executorPrivateJSON(approval)
	if err != nil {
		t.Fatal(err)
	}
	second := strField(f.executorCall(t, f.approvedStart(t, "full", "two", retry), "progress"), "handle")
	if id == second || second == "" {
		t.Fatal("retry did not create a new request")
	}
	writeDecisionFile(t, approval, granted)
	f.executorCall(t, third, "conflict")
	f.executorCall(t, executorRequest("inspect", "one", nil, second), "conflict")
	if f.executorCall(t, start, "progress")["handle"] != id {
		t.Fatal("replay selected retry")
	}
	finishRequest(t, f.store, second, RequestPass)
	f.executorCall(t, executorRequest("result", "two", nil, second), "unknown")
	finishExecutorRequest(t, f.store, second, RequestPass, "")
	receipt := f.executorCall(t, executorRequest("result", "two", nil, second), "receipt")
	data, _ := json.Marshal(receipt)
	if receipt["status"] != "succeeded" || receipt["outcome"] != "complete" || bytes.Contains(data, []byte("/receipts/")) {
		t.Fatal(receipt)
	}
	if all, err := f.store.List(true); err != nil || len(all) != 2 {
		t.Fatal(all, err)
	}
}

func TestExecutorUncertainResultNeverResubmits(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, nil)
	input := executorObject{"head": headOf(t, f.root)}
	start := f.approvedStart(t, "full", "lost", input)
	id := strField(f.executorCall(t, start, "progress"), "handle")
	// An approval taken while the failure was still certain must not outlive it.
	finishExecutorRequest(t, f.store, id, RequestFail, "")
	retry := f.approvedStart(t, "full", "retry", executorObject{"head": input["head"], "rerun_of": id})
	finishRequest(t, f.store, id, RequestUnknown)
	f.executorCall(t, executorRequest("result", "lost", nil, id), "unknown")
	f.executorCall(t, retry, "conflict")
	if err := os.Remove(filepath.Join(f.store.Dir, id+".json")); err != nil {
		t.Fatal(err)
	}
	f.executorCall(t, start, "unknown")
	f.executorCall(t, executorRequest("recover", "lost", nil, ""), "unknown")
	if records, err := f.store.List(true); err != nil || len(records) != 0 {
		t.Fatal(records, err)
	}
}

func TestExecutorClosedWire(t *testing.T) {
	for _, bad := range []string{`{"kind":"request","kind":"request"}`, `{"input":{"head":"a","he\u0061d":"b"}}`, `{"fence":1e0}`, `{"fence":"2"}`, `{"fence":9007199254740992}`, `{}{}`, string([]byte{0xff}), strings.Repeat(" ", executorLimit) + "{}"} {
		if _, err := executorDecode(strings.NewReader(bad)); err == nil {
			t.Fatal("accepted malformed input")
		}
	}
	f := newIntakeFixture(t, nil)
	input := executorObject{"head": headOf(t, f.root), "command": "ignored"}
	f.executorCall(t, executorRequest("start", "cmd", input, ""), "invalid_input")
	req := executorRequest("start", "target", input, "")
	req["target"] = "other"
	f.executorCall(t, req, "denied")
	req["extra"] = "wrong"
	if _, err := f.executorConfig("full").dispatch(t.Context(), f.store, req); err == nil {
		t.Fatal("accepted extra field")
	}
}

func TestExecutorStandardOptionalProfile(t *testing.T) {
	t.Parallel()
	const spec = `ci:
  contract: standard
  dev: &check
    timeout: 1m
    steps:
      - name: unit
        run: "true"
  commit: *check
  integrate: *check
  full: *check
  profiles:
    core:
      timeout: 1m
      admission:
        class: heavy
        priority: normal
        wait_timeout: 10s
      steps:
        - name: unit
          run: "true"
`
	f := newIntakeFixture(t, map[string]string{config.FileName: spec})
	c := f.executorConfig("core")
	head := headOf(t, f.root)
	call := func(req executorObject) executorObject {
		t.Helper()
		out, err := c.dispatch(t.Context(), f.store, req)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	start := call(f.approvedStart(t, "core", "first", executorObject{"head": head}))
	id := strField(start, "handle")
	if !ValidRequestID(id) {
		t.Fatal(start)
	}
	wrong := strings.Repeat("a", 40)
	retry := executorObject{"head": head, "rerun_of": id}
	for _, state := range []string{RequestPass, RequestFail} {
		finishExecutorRequest(t, f.store, id, state, wrong)
		if out := call(executorRequest("result", "first", nil, id)); out["code"] != "unknown" {
			t.Fatal(out)
		}
	}
	// Approve against the pinned revision, then swap the receipt.
	finishExecutorRequest(t, f.store, id, RequestFail, config.StandardCIContractRevision)
	early := f.approvedStart(t, "core", "new", retry)
	finishExecutorRequest(t, f.store, id, RequestFail, wrong)
	if out := call(early); out["code"] != "conflict" {
		t.Fatal(out)
	}
	finishExecutorRequest(t, f.store, id, RequestFail, config.StandardCIContractRevision)
	if out := call(executorRequest("result", "first", nil, id)); out["status"] != "failed" {
		t.Fatal(out)
	}
	second := strField(call(f.approvedStart(t, "core", "new", retry)), "handle")
	if !ValidRequestID(second) || second == id {
		t.Fatal(second)
	}
	finishExecutorRequest(t, f.store, second, RequestPass, config.StandardCIContractRevision)
	if out := call(executorRequest("result", "new", nil, second)); out["outcome"] != "complete" {
		t.Fatal(out)
	}
}
