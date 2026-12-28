package cirun

import (
	"os"
	"testing"
	"time"
)

func TestQueueDebounceAndMaximumWait(t *testing.T) {
	now := time.Unix(10000, 0)
	r := QueueRequestRecord{RequestedAt: now, FirstQueuedAt: now.Add(-8 * time.Minute), QueueDebounce: 5 * time.Minute, QueueMaxWait: 10 * time.Minute}
	if got := queueDebounceUntil(r); !got.Equal(now.Add(2 * time.Minute)) {
		t.Fatalf("maximum wait = %v", got)
	}
	r.QueuePriority = "urgent"
	if !queueDebounceUntil(r).IsZero() {
		t.Fatal("urgent must run immediately")
	}
	r.QueuePriority = "normal"
	r.Attempts = 1
	if !queueDebounceUntil(r).IsZero() {
		t.Fatal("retry must not debounce")
	}
}

func TestQueuePriorityAgingAndFairness(t *testing.T) {
	now := time.Unix(10000, 0)
	older := QueueRequestRecord{ID: "older", State: RequestPending, CommonDir: "a", QueuePriority: "low", RequestedAt: now.Add(-45 * time.Minute)}
	newer := QueueRequestRecord{ID: "newer", State: RequestPending, CommonDir: "b", QueuePriority: "high", RequestedAt: now}
	if got := orderPendingAt([]QueueRequestRecord{newer, older}, time.Time{}, now); got[0].ID != "older" {
		t.Fatalf("aged request should lead: %s", got[0].ID)
	}
	newer.QueuePriority = "urgent"
	if got := orderPendingAt([]QueueRequestRecord{newer, older}, time.Time{}, now); got[0].ID != "older" {
		t.Fatalf("equal rank must preserve fairness: %s", got[0].ID)
	}
}

func TestWeightedQueueAcrossDrains(t *testing.T) {
	t.Setenv(priorityPolicyEnv, "purpose")
	t.Setenv(queuePolicyEnv, "")
	if err := os.Unsetenv(queuePolicyEnv); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(10000, 0)
	var history []QueueRequestRecord
	for i, want := range "HHHHNNLHHHHNNL" {
		var records []QueueRequestRecord
		for id, priority := range map[string]string{"H": "high", "N": "normal", "L": "low"} {
			r := QueueRequestRecord{ID: id, CommonDir: id, State: RequestPending, RequestedAt: now}
			if err := r.setPriority("", priority); err != nil {
				t.Fatal(err)
			}
			records = append(records, r)
		}
		records = append(records, history...)
		got := orderPendingAt(records, now.Add(-time.Hour), now)[0]
		if got.ID != string(want) {
			t.Fatalf("turn %d: got %s, want %c", i, got.ID, want)
		}
		got.State, got.Attempts, got.FirstClaimedAt, got.FinishedAt = RequestPass, 1, now, now
		history = append([]QueueRequestRecord{got}, history...)
		now = now.Add(time.Second)
	}
}

func TestWeightedQueueKeepsStrictAndAgedSlots(t *testing.T) {
	now := time.Unix(10000, 0)
	high := QueueRequestRecord{ID: "H", State: RequestPending, QueuePriority: "high", WeightedTurns: true, RequestedAt: now}
	low := high
	low.ID, low.QueuePriority = "L", "low"
	strict := high
	strict.ID, strict.QueuePriority, strict.WeightedTurns = "S", "normal", false
	aged := low
	aged.ID, aged.RequestedAt = "A", now.Add(-45*time.Minute)
	history := high
	history.State, history.Attempts, history.FirstClaimedAt = RequestRunning, 0, now
	joined := history
	joined.State, joined.Reason = RequestPass, ReasonJoined
	for attempts, want := range []string{"AHSL", "ALSH"} {
		joined.Attempts = attempts
		records := []QueueRequestRecord{high, strict, low, aged, history, history, history, joined}
		var got string
		for _, r := range orderPendingAt(records, now.Add(-time.Hour), now) {
			got += r.ID
		}
		if got != want {
			t.Fatalf("joined after %d attempts: order = %s, want %s", attempts, got, want)
		}
	}
}
