package resourceadmission

import (
	"testing"
	"time"
)

func TestShadowReplaysOverlapsAcrossHours(t *testing.T) {
	dir := shareDir(t)
	at := time.Now().UTC().Truncate(time.Hour).Add(-10 * time.Second)
	// Two holds overlap. One light admission incurs 35 seconds, not 40.
	for _, v := range []struct {
		sec   int
		class string
	}{{-1, "heavy"}, {15, "light"}, {50, "light"}} {
		start := at.Add(time.Duration(v.sec) * time.Second)
		if err := recordUsage(dir, HistoryEntry{StartedAt: start, EndedAt: start.Add(time.Second), Pool: QueuePool, Class: v.class}); err != nil {
			t.Fatal(err)
		}
	}
	if err := recordUsage(dir, HistoryEntry{EndedAt: at.Add(time.Minute), signals: []time.Time{at, at.Add(20 * time.Second)}}); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		mem, swap := i, uint64(i+1)
		sample := IdleSample{At: at.Add(time.Duration(i) * 30 * time.Second), Idle: 70 - i*20, Load: 9 + float64(i), Memory: &mem, Swap: &swap, Current: "start"}
		if err := RecordDrain(dir, DrainEvent{At: sample.At, Reason: "sample_start"}, &sample); err != nil {
			t.Fatal(err)
		}
	}
	hours, err := Observations(t.Context(), dir, at.Add(70*time.Second))
	if err != nil || len(hours) != 2 {
		t.Fatal(hours, err)
	}
	m := hours[0].Usage.Shadow
	if m.Light.Starts != 2 || m.Light.Blocked != 1 || m.Light.Seconds != 35 || m.Light.Max != 35 || hours[1].Usage.Shadow.Heavy.Blocked != 0 {
		t.Fatal(m)
	}
	r := m.Recovery[0]
	if r.Baseline == nil || r.After30 == nil || r.After60 != nil || *r.After30.Memory != 1 || *r.After30.Swap != 2 || r.After30.Idle != 50 || r.After30.Load != 10 {
		t.Fatal(r)
	}
}

func TestShadowOnlyOnSustainedCrossing(t *testing.T) {
	var s intervalStats
	for i := range 6 {
		s.add(time.Unix(100, 0).Add(time.Duration(i)*500*time.Millisecond), map[processKey]float64{{1, 1}: float64(i)}, 1)
	}
	if len(s.marks) != 1 || !s.marks[0].Equal(time.Unix(102, 0)) {
		t.Fatal(s.marks)
	}
}
