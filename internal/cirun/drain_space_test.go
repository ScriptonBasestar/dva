package cirun

import "testing"

func TestQueueRetrySpace(t *testing.T) {
	t.Parallel()
	r := QueueRequestRecord{ID: "a", Head: "sha", Attempts: 1}
	prior := Report{Status: "canceled", Error: "critical device pressure: less than 2 GiB disk space available", Request: &RequestObservation{ID: "a", Head: "sha", Attempt: 1, DiskFreeBefore: 102 * queueGiB},
		Steps: []StepReport{{Status: "succeeded"}, {Status: "succeeded"}, {Status: "canceled"}}}
	if got := retrySpace(r, prior, false); got != 105*queueGiB {
		t.Fatalf("cold: %d", got)
	}
	if got := retrySpace(r, prior, true); got != 55*queueGiB {
		t.Fatalf("warm: %d", got)
	}
	prior.Request.DiskFreeBefore = 0
	if got := retrySpace(r, prior, false); got != 10*queueGiB {
		t.Fatalf("legacy: %d", got)
	}
	r.Fresh = true
	note := drainNote{prior: &prior}
	if need := retrySpace(r, note.priorReport(), false); need > 11*queueGiB || need <= 9*queueGiB {
		t.Fatalf("fresh retry lost pressure threshold: %d", need)
	}
	prior.Request.ID = "other"
	if got := retrySpace(r, prior, false); got != 5*queueGiB {
		t.Fatalf("unrelated: %d", got)
	}
}
