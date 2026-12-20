package cli

import (
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestQueuePrioritySummary(t *testing.T) {
	now := time.Now()
	r := cirun.QueueRequestRecord{State: cirun.RequestPending, CommonDir: "/repo/.git", RequestedAt: now.Add(-15 * time.Minute)}
	p := r.PriorityAt(now)
	if p.Base != "normal" || p.Source != "unknown" || p.Effective != "high" || p.RepositoryID == "" {
		t.Fatalf("legacy observation %+v", p)
	}
	newer := r
	newer.QueuePriority = "high"
	running := r
	running.State = cirun.RequestRunning
	doc := queueSummary([]cirun.QueueRequestRecord{r, newer, running}, now)
	if doc.PendingPriorities["normal"] != 1 || doc.PendingPriorities["high"] != 1 || doc.PendingEffective["urgent"] != 1 || doc.PendingEffective["high"] != 1 || doc.PendingRepositories[p.RepositoryID] != 2 || running.PriorityAt(now).Effective != "" {
		t.Fatalf("unexpected summary %+v", doc)
	}
}
