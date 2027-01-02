package cli

import (
	"bytes"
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
	if doc.PendingPriorities["normal"] != 1 || doc.PendingPriorities["high"] != 1 || doc.PendingEffective["urgent"] != 0 || doc.PendingEffective["high"] != 2 || doc.PendingRepositories[p.RepositoryID] != 2 || running.PriorityAt(now).Effective != "" {
		t.Fatalf("unexpected summary %+v", doc)
	}
}

func TestUrgentConfirmation(t *testing.T) {
	for input, want := range map[string]bool{"yes\n": true, "YES\r\n": true, "no\n": false, "\n": false, "yes": false, "y\n": false} {
		if got := confirmUrgentYield(bytes.NewBufferString(input), cirun.QueueRequestRecord{}); got != want {
			t.Fatalf("input %q: %v", input, got)
		}
	}
}

func TestUrgentRefusesAgent(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "agent")
	if _, err := manualUrgentTTY(); err == nil {
		t.Fatal("agent accepted")
	}
}
