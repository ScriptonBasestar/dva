package cirun

import (
	"testing"
	"time"
)

func TestYieldBudgetReplacementRequiresUnclaimedOptionalLatest(t *testing.T) {
	const oldWarning = "heavy device pressure: memory pressure warning"
	zero := uint64(0)
	base := QueueRequestRecord{State: RequestPending, QueueIntent: QueueIntent{QueuePurpose: "optional"}, QueuePolicy: "latest-pending", LiveJoins: &zero, RequestedAt: time.Unix(1, 0), DrainAttempts: []DrainAttempt{{Reason: reasonYieldFit}}}
	tests := []struct {
		name   string
		change func(*QueueRequestRecord)
		want   bool
	}{
		{"latest pending", func(*QueueRequestRecord) {}, true},
		{"typed load", func(r *QueueRequestRecord) { r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad}} }, true},
		{"typed swap", func(r *QueueRequestRecord) { r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdSwap}} }, true},
		{"typed pressure", func(r *QueueRequestRecord) { r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdPressure}} }, true},
		{"legacy memory warning", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: oldWarning}}
		}, true},
		{"extended memory warning", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: oldWarning + " (unknown)"}}
		}, false},
		{"memory warning with unknown marker", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: oldWarning, PreclaimHold: "unknown"}}
		}, false},
		{"memory warning after claim", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: oldWarning, Worker: &QueueWorker{}}}
		}, false},
		{"legacy swap ceiling", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: "swap used 12884901888 bytes is not below 12884901888"}}
		}, true},
		{"vague swap", func(r *QueueRequestRecord) { r.DrainAttempts = []DrainAttempt{{Reason: "swap used lots"}} }, false},
		{"legacy load", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{Reason: "5-minute load per CPU 0.586 is not below 0.500"}}
		}, false},
		{"load with worker", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad, Worker: &QueueWorker{}}}
		}, false},
		{"load with mode", func(r *QueueRequestRecord) {
			r.DrainAttempts = []DrainAttempt{{PreclaimHold: holdCPULoad, Mode: "load"}}
		}, false},
		{"latest only", func(r *QueueRequestRecord) { r.QueuePolicy = "latest-only" }, true},
		{"all", func(r *QueueRequestRecord) { r.QueuePolicy = "all" }, false},
		{"legacy", func(r *QueueRequestRecord) { r.QueuePolicy = "" }, false},
		{"required", func(r *QueueRequestRecord) { r.QueuePurpose = "required" }, false},
		{"claimed", func(r *QueueRequestRecord) { r.FirstClaimedAt = time.Unix(2, 0) }, false},
		{"attempted", func(r *QueueRequestRecord) { r.Attempts = 1 }, false},
		{"joined", func(r *QueueRequestRecord) { n := uint64(1); r.LiveJoins = &n }, false},
		{"worker", func(r *QueueRequestRecord) { r.DrainAttempts[0].Worker = &QueueWorker{} }, false},
		{"other hold", func(r *QueueRequestRecord) { r.DrainAttempts = append(r.DrainAttempts, DrainAttempt{Reason: "other"}) }, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			r.DrainAttempts = append([]DrainAttempt(nil), base.DrainAttempts...)
			tc.change(&r)
			if got := r.replaceableHistory(); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
			if r.unjoinedBeforeClaim() {
				t.Fatal("must not expand prune or expiration eligibility")
			}
		})
	}
}
