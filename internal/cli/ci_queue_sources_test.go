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
