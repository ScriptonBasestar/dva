package resourceadmission

import (
	"testing"
	"time"
)

func TestStepAndWrapperCounts(t *testing.T) {
	l := Lease{}
	origin := Origin{Repository: "project", Profile: "dev"}
	for range 20 {
		l.recordCommand(2*time.Second, time.Second, origin, 1, "build", intervalStats{supplied: 1, compilers: 3, compilerSamples: 1})
	}
	r := l.result()
	var u HourUsage
	u.add(r)
	if len(r.ExcessDetails) != 16 || len(r.Compilers) != 16 || r.OmittedCompilers != 4 || len(u.Steps) != 1 || u.Steps[0].Burst != 20 || u.Steps[0].CompilerMismatch != 20 || u.Steps[0].Origin != origin {
		t.Fatal(u)
	}
}

func TestConcurrentPointsAndFollowUp(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Hour).Add(-40 * time.Second)
	dir := shareDir(t)
	for _, pool := range []string{QueuePool, ""} {
		r := HistoryEntry{Pool: pool, Priority: "interactive", EndedAt: now.Add(time.Minute), points: map[int64]float64{now.Unix(): 1.25}}
		if err := recordUsage(dir, r); err != nil {
			t.Fatal(err)
		}
	}
	for i, at := range []time.Time{now, now.Add(31 * time.Second), now.Add(time.Minute)} {
		p := IdleSample{At: at, Idle: 51 - i*7, Load: 15 + float64(i), Current: "load"}
		if i == 0 {
			p.Shadow = "would_start"
		}
		if err := RecordDrain(dir, DrainEvent{At: at, Reason: "sample"}, &p); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := Observations(t.Context(), dir, now.Add(time.Minute))
	if err != nil || len(rows) != 2 {
		t.Fatal(err, rows)
	}
	u := rows[1].Usage
	if u.OverlapSamples != 1 || u.PeakCombined != 2.5 {
		t.Fatal(u)
	}
	p := rows[1].Drain.Samples[0]
	if p.After30 == nil || p.After30.Rebounded || p.After60 == nil || !p.After60.Rebounded || p.After60.LoadDelta != 2 {
		t.Fatal(p)
	}
}

func TestUncappedIntervalsAreMeasuredWithoutExcess(t *testing.T) {
	at := time.Unix(100, 0)
	var s intervalStats
	s.add(at.Add(-500*time.Millisecond), map[processKey]float64{{1, 1}: 0}, 0)
	s.add(at, map[processKey]float64{{1, 1}: 1}, 0)
	if s.samples != 1 || s.points[100] != 2 || s.longest != 0 {
		t.Fatal(s)
	}
	s.compilers = 2
	l := Lease{}
	l.recordCommand(time.Second, 500*time.Millisecond, Origin{}, 0, "build", s)
	r := l.result()
	if r.Compilers[0].AboveBudget || r.WorkerSignal != "unknown" || len(r.steps) != 0 {
		t.Fatal(r)
	}
}
