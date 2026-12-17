package cirun

import (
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
