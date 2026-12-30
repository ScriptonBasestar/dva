package resourceadmission

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNodeWorkerEvidence(t *testing.T) {
	now := time.Now()
	a, b := processKey{1, 1}, processKey{2, 2}
	s := intervalStats{workerDir: t.TempDir(), previous: map[processKey]float64{a: 1, b: 1}, at: now}
	current := map[processKey]float64{a: 2, b: 1.2}
	sample := func() { s.sampleNodes(now.Add(500*time.Millisecond), current, []processKey{a, b}, 1) }
	sample()
	if s.node.Peak != 2 || s.node.WorkerCheck != "unknown" || !s.node.SingleExcess {
		t.Fatal(s.node)
	}
	for _, pid := range []string{"3", "1", "2"} {
		if err := os.WriteFile(filepath.Join(s.workerDir, pid), nil, 0600); err != nil {
			t.Fatal(err)
		}
		sample()
		if pid == "1" && (s.node.PeakWorkers != 1 || s.node.WorkerCheck != "observed_within_limit") {
			t.Fatal(s.node)
		}
	}
	var l Lease
	l.recordCommand(time.Second, time.Second, Origin{}, 1, "jest", s)
	if got := l.result().Nodes; len(got) != 1 || got[0].PeakWorkers != 2 || got[0].WorkerCheck != "exceeds_limit" || got[0].SinglePeak != 2 {
		t.Fatal(got)
	}
}
