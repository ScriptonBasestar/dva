package resourceadmission

import "testing"

func TestSummarizeWaitStatus(t *testing.T) {
	entries := []StatusEntry{
		{ID: "private", State: "running", Class: "heavy"},
		{State: "running", Class: "light"},
		{State: "waiting", Class: "heavy"},
		{State: "quarantined", Class: "heavy"},
		{State: "unknown", Class: "light"},
		{State: "running", Class: "unknown"},
	}
	got := SummarizeWaitStatus(entries)
	want := WaitSnapshot{RunningHeavy: 1, RunningLight: 1, Waiting: 1, Quarantined: 1, Other: 2}
	if got != want {
		t.Fatalf("snapshot = %+v, want %+v", got, want)
	}
}
