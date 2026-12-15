package cli

import (
	"testing"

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
	want := localQueueCounts{RepositoryLocalID: records[0].LocalCloneID(), Requests: 2, Pending: 1, Running: 1}
	if got.LocalRepositories[0] != want || len(want.RepositoryLocalID) != 64 ||
		got.LocalRepositories[2] != (localQueueCounts{RepositoryLocalID: "unknown", Requests: 1}) {
		t.Fatalf("unexpected local backlog: %+v", got.LocalRepositories)
	}
	filtered := queueSources(records, queueSourcesFilter{Runtime: "codex"})
	want.Pending, want.Requests = 0, 1
	if len(filtered.LocalRepositories) != 1 || filtered.LocalRepositories[0] != want {
		t.Fatalf("filtered counts: %+v", filtered)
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
