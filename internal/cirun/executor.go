package cirun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"unicode/utf8"
)

const executorVersion = "1.0.0"
const executorID = "dva-ci"
const executorOperation = "ci.queue"
const executorLimit = 64 << 10

var executorName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
var errExecutorMessage = errors.New("invalid executor message")

type executorObject = map[string]any
type executorConfig struct{ Target, Root, Profile, Path string }

func executorDigest(parts ...string) string {
	data, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (c executorConfig) revision() string { return executorDigest(c.Target, c.Root, c.Profile) }

// ServeCIExecutor handles one stdio document. The installer's private binding,
// never the request, selects the worktree and admission profile.
func ServeCIExecutor(ctx context.Context, path string, in io.Reader, out io.Writer) error {
	c, err := readExecutorConfig(path)
	if err != nil {
		return err
	}
	req, err := executorDecode(in)
	if err != nil {
		return err
	}
	store, err := HostRequestStore()
	if err != nil {
		return err
	}
	reply, err := c.dispatch(ctx, store, req)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(reply)
}

func strField(m executorObject, k string) string { s, _ := m[k].(string); return s }

// Only input may be nested. Token-level decoding preserves case, duplicate
// keys and the spelling of numbers, including a string disguised as a fence.
func executorDecode(r io.Reader) (executorObject, error) {
	raw, err := io.ReadAll(io.LimitReader(r, executorLimit+1))
	if err != nil || len(raw) > executorLimit || !utf8.Valid(raw) {
		return nil, errExecutorMessage
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	m, err := executorFields(d, true)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errExecutorMessage
	}
	return m, nil
}

func executorFields(d *json.Decoder, outer bool) (executorObject, error) {
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return nil, errExecutorMessage
	}
	obj := executorObject{}
	for d.More() {
		key, err := d.Token()
		k, ok := key.(string)
		if _, dup := obj[k]; err != nil || !ok || dup {
			return nil, errExecutorMessage
		}
		if outer && k == "input" {
			obj[k], err = executorFields(d, false)
		} else {
			var v any
			v, err = d.Token()
			if outer && k == "fence" {
				n, ok := v.(json.Number)
				i, e := n.Int64()
				if !ok || e != nil || i < 1 || i > 1<<53-1 {
					return nil, errExecutorMessage
				}
				obj[k] = i
			} else {
				s, ok := v.(string)
				if !ok {
					return nil, errExecutorMessage
				}
				obj[k] = s
			}
		}
		if err != nil {
			return nil, errExecutorMessage
		}
	}
	end, err := d.Token()
	if err != nil || end != json.Delim('}') {
		return nil, errExecutorMessage
	}
	return obj, nil
}

func (c executorConfig) manifest(m executorObject) executorObject {
	field := func(required bool) executorObject { return executorObject{"type": "string", "required": required} }
	m["kind"] = "manifest"
	m["versions"] = []string{executorVersion}
	m["revision"] = c.revision()
	m["operations"] = []executorObject{{
		"operation": executorOperation, "effect": "change", "mode": "async",
		"methods":       []string{"validate", "plan", "start", "inspect", "result", "recover"},
		"input_schema":  executorObject{"head": field(true), "base": field(false), "rerun_of": field(false)},
		"output_schema": executorObject{"request_id": field(true), "head": field(true), "state": field(true)},
		"requires_plan": true, "requires_approval": true,
	}}
	return m
}

func executorError(m executorObject, code string) executorObject {
	delete(m, "handle")
	delete(m, "input")
	m["kind"] = "error"
	m["code"] = code
	return m
}

func validExecutorInput(input executorObject) bool {
	if input["head"] == nil {
		return false
	}
	for k, v := range input {
		s, _ := v.(string)
		switch k {
		case "head", "base":
			if !hexObjectName["sha1"].MatchString(s) && !hexObjectName["sha256"].MatchString(s) {
				return false
			}
		case "rerun_of":
			if !ValidRequestID(s) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (c executorConfig) dispatch(ctx context.Context, s RequestStore, m executorObject) (executorObject, error) {
	method := strField(m, "method")
	if m["kind"] != "request" || m["contract_version"] != executorVersion || m["executor_id"] != executorID {
		return nil, errExecutorMessage
	}
	if method == "describe" && len(m) == 4 {
		return c.manifest(m), nil
	}
	if !executorName.MatchString(strField(m, "operation")) || !executorName.MatchString(strField(m, "target")) {
		return nil, errExecutorMessage
	}
	switch method {
	case "validate", "plan", "start", "result", "inspect", "recover":
	default:
		return nil, errExecutorMessage
	}
	input, _ := m["input"].(executorObject)
	handle := strField(m, "handle")
	preview := method == "validate" || method == "plan"
	if method == "start" || preview {
		if input == nil {
			return nil, errExecutorMessage
		}
		delete(m, "input")
	} else if method != "recover" {
		if !ValidRequestID(handle) {
			return nil, errExecutorMessage
		}
		delete(m, "handle")
	}
	var refs executorRefs
	if method == "start" {
		refs = executorRefs{strField(m, "plan_ref"), strField(m, "plan_digest"), strField(m, "approval_ref")}
		delete(m, "plan_ref")
		delete(m, "plan_digest")
		delete(m, "approval_ref")
	}
	if preview {
		if len(m) != 6 {
			return nil, errExecutorMessage
		}
	} else {
		for _, k := range []string{"execution_id", "attempt_id", "idempotency_key", "correlation_id"} {
			if !executorName.MatchString(strField(m, k)) {
				return nil, errExecutorMessage
			}
		}
		if _, ok := m["fence"].(int64); !ok || len(m) != 11 {
			return nil, errExecutorMessage
		}
	}
	if m["target"] != c.Target || m["operation"] != executorOperation {
		return executorError(m, "denied"), nil
	}
	if input != nil && !validExecutorInput(input) {
		return executorError(m, "invalid_input"), nil
	}
	attempt := newExecutorAttempt(c, m, input)
	if method == "start" {
		if !refs.valid() {
			return executorError(m, "denied"), nil
		}
		// Exact replay can return existing evidence after revocation. Observation
		// methods use the same identity without knowing any approval material.
		attempt.input = executorDigest(attempt.input, refs.plan, refs.digest, refs.approval)
	}
	if !preview {
		if method != "start" {
			attempt.input = ""
		}
		rec, code := attempt.lookup(s, handle)
		if code != "not_found" || method != "start" {
			return executorReply(m, rec, code), nil
		}
	}
	// Only the clean, currently checked-out commit is authorized. Passing a SHA
	// from an untrusted ref must never select executable configuration.
	in := IntakeRequest{Dir: c.Root, Profile: c.Profile, CheckDirty: true, Policy: "all", Base: strField(input, "base"), Rerun: attempt.retry != "", QueueIntent: QueueIntent{QueuePurpose: "required"}}
	rec, refusal, err := prepareQueueRequest(ctx, in, &attempt.contract)
	if err != nil {
		return executorError(m, "unknown"), nil
	}
	if refusal != nil || rec.Root != c.Root || rec.Head != input["head"] || rec.Profile != c.Profile {
		return executorError(m, "invalid_input"), nil
	}
	if preview {
		if attempt.retry != "" {
			last, err := s.LastByKey(rec.Key)
			if err != nil || last == nil || last.ID != attempt.retry || last.State != RequestFail {
				return executorError(m, "conflict"), nil
			}
			if !s.executorFailure(*last, attempt.contract) {
				return executorError(m, "unknown"), nil
			}
		}
		if method == "plan" {
			return c.plan(s, m, rec, attempt.retry), nil
		}
		m["kind"] = "validated"
		return m, nil
	}
	source := queueSubmission(ctx, rec)
	source.PurposeSource = "explicit"
	source.IntakePath = IntakePathExplicitHead
	selected, code := attempt.submit(ctx, s, rec, source, func() string {
		return c.authorize(ctx, s, in, rec, attempt.retry, refs, strField(m, "idempotency_key"), attempt.fence)
	})
	return executorReply(m, selected, code), nil
}

func executorReply(m executorObject, r QueueRequestRecord, code string) executorObject {
	if code != "" {
		return executorError(m, code)
	}
	m["handle"] = r.ID
	if m["method"] == "start" || m["method"] == "recover" || r.Live() {
		m["kind"] = "progress"
		m["status"] = "accepted"
		if r.State == RequestRunning {
			m["status"] = "running"
		}
		return m
	}
	switch r.State {
	case RequestPass:
		m["status"], m["outcome"] = "succeeded", "complete"
	case RequestFail, RequestSkipped:
		m["status"], m["outcome"] = "failed", "partial"
	case RequestCancelled:
		m["status"], m["outcome"] = "cancelled", "partial"
	default:
		return executorError(m, "unknown")
	}
	m["kind"] = "receipt"
	m["effects"] = executorObject{"queue": "applied"}
	m["evidence"] = []string{"dva:request:" + r.ID}
	m["output"] = executorObject{"request_id": r.ID, "head": r.Head, "state": r.State}
	return m
}
