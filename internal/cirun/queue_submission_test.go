//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// Existing store tests do not run the intake's origin lookup.
func (s RequestStore) submit(rec QueueRequestRecord, rerun bool) (submitResult, error) {
	return s.submitObserved(rec, rerun, QueueSubmission{QueueIntent: rec.QueueIntent})
}

// submitObserved exercises store deduplication without an intake decision.
func (s RequestStore) submitObserved(rec QueueRequestRecord, rerun bool, source QueueSubmission) (submitResult, error) {
	return s.submitWithDecision(rec, rerun, source, nil)
}

func TestSubmissionOrigin(t *testing.T) {
	env := map[string]string{"CODEX_THREAD_ID": "private-thread", "GIT_WORK_HOST": "mst", "DVA_CI_TRIGGER": "post_integration", "CE_TASK_ID": "task-7", "DVA_CI_REPOSITORY_ID": "dva", "DVA_CI_ORCHESTRATOR": "herdr"}
	read := func(k string) string { return env[k] }
	s := submissionOrigin(read)
	if s.Kind != "ai_agent" || s.Runtime != "codex" || s.HostID != "mst" || s.Trigger != "post_integration" || s.TaskID != "task-7" || s.RepositoryID != "dva" || s.Orchestrator != "herdr" || len(s.SessionID) != 64 {
		t.Fatalf("unexpected: %+v", s)
	}
	b, err := json.Marshal(s)
	if err != nil || strings.Contains(string(b), "private-thread") {
		t.Fatalf("session data leaked or encoding failed: %v", err)
	}
	env["GITLAB_CI"] = "true"
	env["CI_PIPELINE_ID"] = "123"
	if ci := submissionOrigin(read); ci.Runtime != "gitlab-runner" || ci.PipelineID != "123" || ci.SessionID != "" {
		t.Fatal(ci)
	}
	env["PIPECHAIN_BUILD_ID"] = "build-2"
	if pc := submissionOrigin(read); pc.Runtime != "pipechain" || pc.BuildID != "build-2" {
		t.Fatal(pc)
	}
	env = map[string]string{"DVA_CI_TASK_ID": "../../oops", "GIT_WORK_HOST": "bad\nlabel", "DVA_CI_TRIGGER": "free text", "AI_AGENT": "unrecognized"}
	if bad := submissionOrigin(read); bad.TaskID != "" || bad.HostID != "" || bad.Runtime != "unknown" || bad.Trigger != "unknown" {
		t.Fatal(bad)
	}
}

func TestAgentPurposeBeforeDefaults(t *testing.T) {
	for _, name := range []string{"PIPECHAIN_BUILD_ID", "GITLAB_CI", "DVA_CI_TRIGGER", "DVA_CI_PURPOSE_REF"} {
		t.Setenv(name, "")
	}
	t.Setenv("DVA_CI_RUNTIME", "codex")
	cfg := strings.Replace(intakeConfig, "full:", "full:\n      queue_policy: latest-pending", 1)
	f := newIntakeFixture(t, map[string]string{"dva.yml": cfg})
	first := f.submit(t, IntakeRequest{IntakePath: IntakePathCheckout, CheckDirty: true})
	if first.Intake != IntakeRecorded || len(first.Warnings) != 1 || first.Warnings[0] != IntakeWarningPurposeOmitted {
		t.Fatalf("missing purpose advisory: %+v", first)
	}
	t.Setenv("DVA_CI_TRIGGER", "agent")
	joined := f.submit(t, IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: "user"}, IntakePath: IntakePathCheckout, CheckDirty: true})
	if joined.Intake != IntakeLive || len(joined.Warnings) != 1 || joined.Warnings[0] != PurposeUnverified || joined.Record.ID != first.Record.ID {
		t.Fatalf("explicit join: %+v", joined)
	}
	got, err := f.store.Get(first.Record.ID)
	if err != nil || len(got.Submissions) != 2 {
		t.Fatalf("submissions: %+v %v", got, err)
	}
	a, b := got.Submissions[0], got.Submissions[1]
	if a.PurposeSource != "policy" || a.QueuePurpose != "optional" || a.Trigger != "unknown" ||
		b.PurposeSource != "explicit" || b.QueuePurpose != "user" || b.Trigger != "agent" || got.QueuePurpose != "optional" {
		t.Fatalf("submission intent: %+v", got.Submissions)
	}
	handoff := f.submit(t, IntakeRequest{IntakePath: IntakePathWaitHandoff, CheckDirty: true})
	if handoff.Intake != IntakeLive || len(handoff.Warnings) != 0 {
		t.Fatalf("wait handoff: %+v", handoff)
	}
}

func TestSubmissionSourcesShareKey(t *testing.T) {
	f := newIntakeFixture(t, map[string]string{"dva.yml": intakeConfig})
	for _, name := range []string{"PIPECHAIN_BUILD_ID", "GITLAB_CI", "DVA_CI_TASK_ID"} {
		t.Setenv(name, "")
	}
	t.Setenv("DVA_CI_RUNTIME", "codex")
	t.Setenv("CE_TASK_ID", "first")
	first := f.submit(t, IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: "optional"}, IntakePath: IntakePathCheckout})
	if first.Intake != IntakeRecorded || len(first.Record.Submissions) != 1 {
		t.Fatalf("first: %+v", first)
	}
	t.Setenv("DVA_CI_RUNTIME", "terminal")
	t.Setenv("CE_TASK_ID", "second")
	joined := f.submit(t, IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: "user"}, IntakePath: IntakePathWaitHandoff})
	if joined.Intake != IntakeLive || joined.Record.ID != first.Record.ID {
		t.Fatalf("join: %+v", joined)
	}
	got, err := f.store.Get(first.Record.ID)
	if err != nil || len(got.Submissions) != 2 || got.LiveJoins == nil || *got.LiveJoins != 1 {
		t.Fatalf("record: %+v %v", got, err)
	}
	a, b := got.Submissions[0], got.Submissions[1]
	local, err := RepositoryLocalID(context.Background(), f.root)
	if err != nil || a.RepositoryLocalID != local || a.Branch == "" || a.Outcome != "recorded" || a.Runtime != "codex" || a.TaskID != "first" || a.QueuePurpose != "optional" || !a.At.Equal(got.RequestedAt) {
		t.Fatalf("origin: %+v %v", a, err)
	}
	if a.IntakePath != IntakePathCheckout || b.IntakePath != IntakePathWaitHandoff || b.Outcome != "joined" || b.Runtime != "terminal" || b.TaskID != "second" || b.QueuePurpose != "user" || got.QueuePurpose != "optional" {
		t.Fatalf("join: %+v", b)
	}
}

func TestQueueSubmissionBoundAndRepeat(t *testing.T) {
	s := newTestStore(t)
	r := testRecord("one")
	r.QueueIntent = QueueIntent{QueuePurpose: "optional", QueueSeries: "same"}
	if _, err := s.submit(r, false); err != nil {
		t.Fatal(err)
	}
	repeat, err := s.submit(r, false)
	if err != nil || len(repeat.Record.Submissions) != 2 || repeat.Record.Submissions[1].Outcome != "repeated" || *repeat.Record.LiveJoins != 0 {
		t.Fatalf("repeat: %+v %v", repeat, err)
	}
	for i := range maxQueueSubmissions {
		repeat.Record.observeSubmission(QueueSubmission{TaskID: strings.Repeat("x", i+1)})
	}
	history := repeat.Record.Submissions
	if len(history) != maxQueueSubmissions || repeat.Record.SubmissionsDropped != 2 || history[0].Outcome != "recorded" || len(history[len(history)-1].TaskID) != maxQueueSubmissions {
		t.Fatal(history)
	}
}

func TestNewAgentUserRequiresReference(t *testing.T) {
	for _, key := range []string{"PIPECHAIN_BUILD_ID", "GITLAB_CI", "DVA_CI_PURPOSE_REF"} {
		t.Setenv(key, "")
	}
	t.Setenv("DVA_CI_RUNTIME", "codex")
	f := newIntakeFixture(t, nil)
	in := IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: "user"}}
	if got := f.submit(t, in); got.State != RequestRejected || !strings.Contains(got.Detail, "DVA_CI_PURPOSE_REF") {
		t.Fatal(got)
	}
	t.Setenv("DVA_CI_PURPOSE_REF", "user:instruction-42")
	if got := f.submit(t, in); got.Intake != IntakeRecorded {
		t.Fatal(got)
	}
}
