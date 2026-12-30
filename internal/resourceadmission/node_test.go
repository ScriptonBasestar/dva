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

func TestNodeSustainedAndUnknown(t *testing.T) {
	at := time.Unix(100, 0)
	s := intervalStats{leader: 10, workerDir: t.TempDir(), node: NodeObservation{Runner: "jest", Limit: 1}}
	ids := []processKey{{1, 1}, {2, 2}}
	for _, name := range []string{"1", "2"} {
		if err := os.WriteFile(filepath.Join(s.workerDir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 7 {
		now := at.Add(time.Duration(i) * 500 * time.Millisecond)
		s.sampleNodes(now, nil, ids, 1)
		s.add(now, nil, 1)
	}
	if !s.node.WorkerSustained || len(s.marks) != 1 || !s.marks[0].Equal(at.Add(2*time.Second)) {
		t.Fatal(s)
	}
	var l Lease
	l.recordCommand(time.Second, 3*time.Second, Origin{}, 1, "test", s)
	s.node = NodeObservation{Runner: "jest"}
	s.marks = nil
	l.recordCommand(time.Second, 3*time.Second, Origin{}, 1, "test", s)
	s.node = NodeObservation{Runner: "jest", WorkerCheck: "observed_within_limit", Samples: 5, PeakWorkers: 1}
	l.recordCommand(time.Second, 3*time.Second, Origin{}, 1, "test", s)
	u := &HourUsage{}
	u.add(l.result())
	simulateHolds([]Hour{{Usage: u}})
	r := u.Runners["jest"]
	if r.Commands != 3 || r.Observed != 2 || r.Unknown["no_live_node_sample"] != 1 || *r.WithinRate != 0.5 || *r.SustainedRate != 0.5 || r.CPU != 0 {
		t.Fatal(r)
	}
}
