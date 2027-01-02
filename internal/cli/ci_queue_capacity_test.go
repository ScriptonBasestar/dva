//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"reflect"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
)

func TestQueueCapacityRefusalOutput(t *testing.T) {
	const otherID = "20261205T010202Z-89abcdef"
	const detail = "replaceable heavy pending limit 2 (host heavy pending 4). Do not retry automatically."
	headA, headB := strings.Repeat("a", 40), strings.Repeat("b", 40)
	stubQueue(t, nil, cirun.IntakeResult{State: cirun.RequestRejected, Reason: "repository_pending_limit", ExitCode: 2, Detail: detail,
		Capacity: &cirun.QueueCapacity{Repository: "clone", HostPending: 4, HostOptional: 3, HostLimit: 10, Limit: 2, Action: "integrate_then_submit",
			Conflicts: []cirun.PendingConflict{
				{ID: testRequestID, Profile: "full", Head: headA, Task: "TASK-662", OtherSession: true},
				{ID: otherID, Profile: "full", Head: headB},
			}}})
	cmd := queueFlags(t, "--queue")
	cmd.SetContext(t.Context())

	output.ResetStdoutDocument()
	var err error
	data := captureStdout(t, func() { err = runQueueIntake(cmd, []string{"full"}) })
	if code := exitCodeOf(t, err); code != 2 {
		t.Errorf("JSON exit code = %d, want 2", code)
	}
	doc := decodeDocument(t, data)
	if doc["state"] != cirun.RequestRejected || doc["reason"] != "repository_pending_limit" || doc["detail"] != detail {
		t.Errorf("refusal = %v", doc)
	}
	want := map[string]any{
		"host_pending_optional_heavy": 3.0, "host_optional_heavy_limit": 10.0, "repository_local_id": "clone",
		"host_pending_heavy": 4.0, "limit": 2.0, "action": "integrate_then_submit", "automatic_retry": false,
		"conflicts": []any{
			map[string]any{"request_id": testRequestID, "profile": "full", "head": headA, "task": "TASK-662", "other_session": true},
			map[string]any{"request_id": otherID, "profile": "full", "head": headB},
		},
	}
	if got := doc["capacity"]; !reflect.DeepEqual(got, want) {
		t.Errorf("capacity = %#v, want %#v", got, want)
	}

	jsonOutput = false
	var human bytes.Buffer
	cmd.SetOut(&human)
	if code := exitCodeOf(t, runQueueIntake(cmd, []string{"full"})); code != 2 {
		t.Errorf("text exit code = %d, want 2", code)
	}
	for _, line := range []string{
		"reason repository_pending_limit", detail,
		"\n  " + testRequestID + " full " + headA + " task=TASK-662 other_session=true",
		"\n  " + otherID + " full " + headB + " task= other_session=false",
	} {
		if !strings.Contains(human.String(), line) {
			t.Errorf("text lacks %q:\n%s", line, human.String())
		}
	}
}
