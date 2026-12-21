package cirun

import (
	"testing"
	"time"
)

func TestRepositoryTurnsAcrossDrains(t *testing.T) {
	at := func(n int64) time.Time { return time.Unix(n, 0) }
	req := func(id, repo string, n int64) QueueRequestRecord {
		return QueueRequestRecord{ID: id, CommonDir: repo, State: RequestPending, RequestedAt: at(n)}
	}
	a, b, c, d := req("a", "shared", 1), req("b", "shared", 2), req("c", "other", 3), req("d", "next", 5)
	a.Top, b.Top = "worktree-1", "worktree-2"
	check := func(expected string, records ...QueueRequestRecord) {
		t.Helper()
		got := ""
		for _, r := range orderPending(records, at(0)) {
			got += r.ID
		}
		if got != expected {
			t.Fatalf("order %q, want %q", got, expected)
		}
	}
	check("abcd", b, c, d, a)
	a.State, a.Attempts, a.FinishedAt = RequestPass, 1, at(4)
	check("cbd", d, b, a, c)
	c.State, c.Attempts, c.FinishedAt = RequestFail, 1, at(6)
	check("bd", a, b, c, d)
	c.State, c.Attempts, c.FinishedAt = RequestPending, 0, time.Time{}
	a.Reason = ReasonJoined
	check("bcd", a, b, c, d)
	a.Reason = ""
	a.FinishedAt = at(-1)
	check("bcd", a, b, c, d)
	a.State, a.RetryQueuedAt = RequestPending, at(4)
	check("cbad", a, b, c, d)
}

func TestIdleQueuePositionUsesRepositoryTurnsWithoutMutatingRecords(t *testing.T) {
	now := time.Unix(10000, 0)
	heavy := RequestEstimate{Class: "heavy", Timeout: "1m", WaitTimeout: "1m"}
	records := []QueueRequestRecord{
		{ID: "old-a", CommonDir: "a", State: RequestPending, RequestedAt: now.Add(-4 * time.Hour), QueueIntent: QueueIntent{QueuePurpose: "user"}, Estimate: heavy},
		{ID: "old-b", CommonDir: "b", State: RequestPending, RequestedAt: now.Add(-3 * time.Hour), QueueIntent: QueueIntent{QueuePurpose: "required"}, Estimate: heavy},
		{ID: "optional", CommonDir: "c", State: RequestPending, RequestedAt: now.Add(-5 * time.Hour), QueueIntent: QueueIntent{QueuePurpose: "optional"}, Estimate: heavy},
		{ID: "done-a", CommonDir: "a", State: RequestPass, Attempts: 1, FinishedAt: now.Add(-time.Hour)},
	}
	before, eligible, found := IdleQueuePosition(records, "old-a", now.Add(-24*time.Hour), now)
	if !found || !eligible || before != 1 || records[0].ID != "old-a" || records[3].ID != "done-a" {
		t.Fatalf("position = %d %t %t, records = %+v", before, eligible, found, records)
	}
	before, eligible, found = IdleQueuePosition(records, "absent", now.Add(-24*time.Hour), now)
	if found || eligible || before != 0 {
		t.Fatalf("absent = %d %t %t", before, eligible, found)
	}
}
