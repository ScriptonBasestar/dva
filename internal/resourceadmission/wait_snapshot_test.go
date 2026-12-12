package resourceadmission

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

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

type cancelAfterChecks struct {
	context.Context
	checks, limit int
}

func (c *cancelAfterChecks) Err() error {
	c.checks++
	if c.checks >= c.limit {
		return context.Canceled
	}
	return nil
}

func TestReadEntriesStopsOnCancellation(t *testing.T) {
	dir := t.TempDir()
	for i := range 8 {
		if err := writeEntry(dir, entry{ID: fmt.Sprintf("%032x", i), Policy: "test", State: "waiting"}); err != nil {
			t.Fatal(err)
		}
	}
	ctx := &cancelAfterChecks{Context: context.Background(), limit: 5}
	entries, err := readEntriesContext(ctx, dir)
	if !errors.Is(err, context.Canceled) || entries != nil {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
}

func TestStatusRejectsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Status(ctx, t.TempDir(), "test"); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want canceled", err)
	}
}
