package config

import "testing"

func TestQueuePolicyValidation(t *testing.T) {
	for _, p := range []CIProfile{{QueuePolicy: "later"}, {QueuePriority: "bad"}, {QueuePolicy: "latest-only", Fresh: true}, {QueuePolicy: "all", QueueDebounce: "1s", QueueMaxWait: "1m"}, {QueuePolicy: "latest-pending", QueueDebounce: "10m", QueueMaxWait: "2m"}} {
		if validateQueuePolicy("full", p) == nil {
			t.Fatalf("accepted %+v", p)
		}
	}
}
