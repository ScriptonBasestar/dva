package cli

import (
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestPendingPressureScopes(t *testing.T) {
	r := cirun.QueueRequestRecord{State: cirun.RequestPending, CommonDir: "/repo", Top: "/one", RelPath: ".", Profile: "full", Head: "a"}
	records := []cirun.QueueRequestRecord{r}
	r.Top = "/two"
	records = append(records, r)
	for _, head := range []string{"b", "c"} {
		r.Head = head
		records = append(records, r)
	}
	for _, change := range []func(*cirun.QueueRequestRecord){
		func(r *cirun.QueueRequestRecord) { r.CommonDir = "/another" },
		func(r *cirun.QueueRequestRecord) { r.Base = "b" },
		func(r *cirun.QueueRequestRecord) { r.Profile = "commit" },
		func(r *cirun.QueueRequestRecord) { r.RelPath = "app" },
		func(r *cirun.QueueRequestRecord) { r.Subproject = "app" },
		func(r *cirun.QueueRequestRecord) { r.Head = "" },
		func(r *cirun.QueueRequestRecord) { r.State = cirun.RequestRunning },
		func(r *cirun.QueueRequestRecord) { r.State = cirun.RequestPass },
	} {
		other := r
		change(&other)
		records = append(records, other)
	}
	got := queueSummary(records, time.Now()).Pressure
	want := queuePressure{PurposeAudit: purposeAudit{MissingOrigin: 10}, Scopes: 6, MultiHeadScopes: 1, DistinctHeads: 8, SameHeadAdditional: 1, MissingIdentity: 1}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestQueuePurposeAuditUsesInitialSubmission(t *testing.T) {
	user := cirun.QueueIntent{QueuePurpose: "user"}
	agent := cirun.QueueSubmission{QueueIntent: user, Outcome: "recorded", Kind: "ai_agent", Trigger: "unknown"}
	manual, joined := agent, agent
	manual.Trigger = "manual"
	joined.Outcome = "live"
	r := cirun.QueueRequestRecord{QueueIntent: user, State: cirun.RequestPending}
	var records []cirun.QueueRequestRecord
	for _, subs := range [][]cirun.QueueSubmission{{agent, joined}, {manual}, {joined}, nil} {
		r.Submissions = subs
		records = append(records, r)
	}
	r.QueuePurpose = "optional"
	r.Submissions = []cirun.QueueSubmission{agent}
	records = append(records, r)
	doc := queueSummary(records, time.Now())
	want := purposeAudit{MissingOrigin: 2, PurposeMismatch: 1, MissingReference: 2, NonExplicit: 2, UserViaAgent: 2, UserViaAgentUnknownTrigger: 1}
	if doc.Pressure.PurposeAudit != want || doc.PendingPurposes["user"] != 4 || doc.PendingPurposes["optional"] != 1 {
		t.Fatalf("audit=%+v purposes=%v", doc.Pressure.PurposeAudit, doc.PendingPurposes)
	}
}
