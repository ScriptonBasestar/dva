package cli

import (
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestQueueSourcesRetainsUnknownLegacyAndCountsJoins(t *testing.T) {
	records := []cirun.QueueRequestRecord{
		{ID: "one", Profile: "commit", Submissions: []cirun.QueueSubmission{
			{Outcome: "recorded", Kind: "ai_agent", Runtime: "codex", HostID: "mst", TaskID: "task1", Trigger: "agent"},
			{Outcome: "joined", Kind: "ai_agent", Runtime: "codex", HostID: "mst", TaskID: "task1", Trigger: "agent"},
			{Outcome: "joined", Kind: "human", Runtime: "terminal", HostID: "mbp"},
		}, SubmissionsDropped: 2},
		{ID: "two", Profile: "commit", Submissions: []cirun.QueueSubmission{
			{Outcome: "joined", Kind: "ai_agent", Runtime: "claude", HostID: "mst"},
		}},
		{ID: "three", Profile: "full"},
	}
	doc := queueSources(records, queueSourcesFilter{})
	if doc.MatchingRequests != 3 || doc.RetainedSubmissions != 4 ||
		doc.LegacyUnknownRequests != 2 || doc.DroppedInMatchingRequests != 2 {
		t.Fatalf("unexpected counts: %+v", doc)
	}
	var codex *queueSourceGroup
	for i := range doc.Groups {
		if doc.Groups[i].Runtime == "codex" {
			codex = &doc.Groups[i]
		}
	}
	if codex == nil || codex.RetainedSubmissions != 2 || codex.DistinctRequests != 1 {
		t.Fatalf("duplicate observations must share a request: %+v", codex)
	}
	if firstQueueSubmitter(records[1]) != nil || firstQueueSubmitter(records[0]).Runtime != "codex" {
		t.Fatal("a later join must not become the legacy initial submitter")
	}
}

func TestQueueSourcesLocalCountsArePerMatchingRequest(t *testing.T) {
	records := []cirun.QueueRequestRecord{
		{CommonDir: "/gone/repo/.git", State: "pending"},
		{CommonDir: "/gone/repo/.git", State: "running", Submissions: []cirun.QueueSubmission{
			{Outcome: "recorded", Runtime: "codex"}, {Outcome: "joined", Runtime: "codex"},
		}},
		{CommonDir: "/other/repo/.git", State: "pass"},
		{State: "fail"},
	}
	got := queueSources(records, queueSourcesFilter{})
	if len(got.LocalRepositories) != 3 || got.MatchingRequests != 4 {
		t.Fatalf("unexpected clone totals: %+v", got)
	}
	first, last := got.LocalRepositories[0], got.LocalRepositories[2]
	if first.RepositoryLocalID != records[0].LocalCloneID() || len(first.RepositoryLocalID) != 64 ||
		first.Requests != 2 || first.Pending != 1 || first.Running != 1 || first.UnknownAge != 1 ||
		last.RepositoryLocalID != "unknown" || last.Requests != 1 || last.Pending != 0 || last.Running != 0 {
		t.Fatalf("unexpected local backlog: %+v", got.LocalRepositories)
	}
	filtered := queueSources(records, queueSourcesFilter{Runtime: "codex"})
	if len(filtered.LocalRepositories) != 1 || filtered.LocalRepositories[0].RepositoryLocalID != first.RepositoryLocalID ||
		filtered.LocalRepositories[0].Requests != 1 || filtered.LocalRepositories[0].Running != 1 ||
		filtered.LocalRepositories[0].Pending != 0 || len(filtered.LocalRepositories[0].LastReasons) != 0 {
		t.Fatalf("filtered counts: %+v", filtered)
	}
}

func TestQueueSourcesPendingPressure(t *testing.T) {
	now := time.Unix(1800000000, 0)
	records := []cirun.QueueRequestRecord{
		{State: "pending", RequestedAt: now.Add(-24 * time.Hour), QueueIntent: cirun.QueueIntent{QueuePurpose: "optional"},
			DrainAttempts: []cirun.DrainAttempt{{Reason: "heavy work is held in the focus window"}},
			Submissions:   []cirun.QueueSubmission{{Outcome: "recorded"}, {Outcome: "joined"}}},
		{State: "pending", RequestedAt: now.Add(time.Minute)},
		{State: "pending", RequestedAt: now.Add(-24*time.Hour + time.Second)},
		{State: "pass", RequestedAt: now.Add(-48 * time.Hour)},
	}
	g := queueSourcesAt(records, queueSourcesFilter{}, now).LocalRepositories[0]
	if g.Pending != 3 || g.Delayed != 1 || g.UnknownAge != 1 || g.LastReasons["focus"] != 1 ||
		g.LastReasons["unobserved"] != 2 || g.Purposes["optional"] != 1 || g.Purposes["unknown"] != 2 ||
		g.Classes["unknown"] != 3 {
		t.Fatalf("unexpected pending breakdown: %+v", g)
	}
}

func TestQueueSourcesSeparatesRepositories(t *testing.T) {
	records := []cirun.QueueRequestRecord{
		{Profile: "commit", Submissions: []cirun.QueueSubmission{{Outcome: "recorded", RepositoryID: "one"}}},
		{Profile: "commit", Submissions: []cirun.QueueSubmission{{Outcome: "recorded", RepositoryID: "two"}}},
		{Profile: "commit"},
	}
	if got := queueSources(records, queueSourcesFilter{}); len(got.Groups) != 3 {
		t.Fatalf("repositories merged: %+v", got)
	}
	got := queueSources(records, queueSourcesFilter{Repository: "one"})
	if got.MatchingRequests != 1 || len(got.Groups) != 1 || got.Groups[0].Repository != "one" {
		t.Fatalf("wrong repository: %+v", got)
	}
}

func TestQueueSourcesFiltersAndUnknown(t *testing.T) {
	records := []cirun.QueueRequestRecord{
		{Profile: "commit", Submissions: []cirun.QueueSubmission{
			{Outcome: "recorded", Runtime: "codex", HostID: "mst", TaskID: "a"},
			{Outcome: "joined", Runtime: "claude", HostID: "mbp", TaskID: "b"},
		}},
		{Profile: "full"},
	}
	doc := queueSources(records, queueSourcesFilter{Runtime: "claude", Host: "mbp", Task: "b", Profile: "commit"})
	if doc.MatchingRequests != 1 || doc.RetainedSubmissions != 1 || len(doc.Groups) != 1 {
		t.Fatalf("filtered counts: %+v", doc)
	}
	doc = queueSources(records, queueSourcesFilter{Runtime: "unknown"})
	if doc.MatchingRequests != 1 || doc.LegacyUnknownRequests != 1 || doc.RetainedSubmissions != 0 {
		t.Fatalf("unknown legacy origin: %+v", doc)
	}
}
