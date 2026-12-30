package cli

import (
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestRequiredQueueOrigin(t *testing.T) {
	t.Parallel()
	r := cirun.QueueRequestRecord{State: cirun.RequestPending, Head: "one", Base: "base", Attempts: 1, Reason: "timed_out"}
	r.Submissions = []cirun.QueueSubmission{{Outcome: "recorded", IntakePath: cirun.IntakePathWaitHandoff, PurposeSource: "unspecified"}}
	if got := intakeDetails(r); got.Purpose != "" || got.Intake != cirun.IntakePathWaitHandoff || got.PurposeSource != "unspecified" || got.Action != "keep_request_id" {
		t.Fatal("inferred required purpose")
	}
	r.QueuePurpose = "required"
	r.Submissions = []cirun.QueueSubmission{{Outcome: "joined", IntakePath: cirun.IntakePathWaitHandoff}}
	if intakeDetails(r).Intake != "unknown" {
		t.Fatal("join mistaken for original intake")
	}
	for _, path := range []string{cirun.IntakePathExplicitHead, cirun.IntakePathWaitHandoff} {
		r.Submissions[0] = cirun.QueueSubmission{Outcome: "recorded", IntakePath: path, PurposeSource: "explicit"}
		got := intakeDetails(r)
		if got.Purpose != "required" || got.Intake != path || got.PurposeSource != "explicit" || got.Action != "keep_request_id" || got.RetryReason != "timed_out" || got.Head != r.Head || got.Base != r.Base {
			t.Fatalf("obligation: %+v", got)
		}
	}
}
