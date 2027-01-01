package cirun

import (
	"context"
	"testing"
	"time"
)

func TestShadowRuntimeFallback(t *testing.T) {
	at := time.Unix(500, 0)
	if start := shadowStart(QueueRequestRecord{}, Report{StartedAt: at}); !start.Equal(at) {
		t.Fatal(start)
	}
}

func TestFailureDuration(t *testing.T) {
	peers := []time.Duration{60, 30, 20, 40, 10}
	for i := range peers {
		peers[i] *= time.Minute
	}
	for _, tc := range []struct {
		name                 string
		success, fail, early int
		want                 float64
	}{
		{"short failure is quarter weight", 0, 4, 1, (80 + 1) / 2.25},
		{"quarter boundary is full weight", 0, 10, 0, 30},
		{"failure beyond peer P80 uses timeout", 0, 50, 0, 170.0 / 3},
		{"success floor", 24, 1, 1, 24},
		{"long failure floor", 24, 33, 0, 33},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := shadowJob{limit: time.Hour}
			if tc.success > 0 {
				j.limit = time.Duration(tc.success) * time.Minute
				j.row.Samples = 1
			}
			j.predictDuration([]time.Duration{time.Duration(tc.fail) * time.Minute}, peers)
			if j.predicted != tc.want || j.row.Early != tc.early || j.row.Failures != 1 {
				t.Fatalf("%+v", j)
			}
		})
	}
}

func TestShadowFailureHistoryAtArrival(t *testing.T) {
	start := time.Unix(100, 0)
	var jobs []*shadowJob
	for i := range 12 {
		a := start.Add(time.Duration(i) * time.Minute)
		j := &shadowJob{arrival: a, start: a, end: a.Add(time.Minute), limit: time.Hour, row: ShadowRow{Observed: &ResourceCost{1, 20, true}}}
		jobs = append(jobs, j)
	}
	jobs[0].arrival = start.Add(-time.Hour)
	jobs[0].start = jobs[0].arrival
	jobs[0].end = start
	jobs[9].row.Observed.Measured = false
	jobs[10].end = jobs[11].arrival.Add(time.Hour)
	predictShadow(jobs)
	r := jobs[11].row
	if r.Failures != 8 || r.Early != 8 || r.Samples != 0 || r.PredictedMS != 1830000 || r.Estimate.Points != 68 {
		t.Fatalf("%+v", r)
	}
}

func TestShadowScoreOrder(t *testing.T) {
	now := time.Unix(123456, 0)
	makeJob := func(id, repo string, age, duration int) *shadowJob {
		return &shadowJob{key: shadowKey{repo: repo}, arrival: now.Add(-time.Duration(age) * time.Minute), predicted: float64(duration), row: ShadowRow{ID: id, SubmittedClass: "heavy", Estimate: ResourceCost{Points: 40}}}
	}
	older := makeJob("a", "repo", 180, 30)
	newer := makeJob("b", "repo", 180, 30)
	short := makeJob("c", "next", 120, 15)
	tied := makeJob("d", "last", 120, 15)
	young := makeJob("e", "last", 4, 1)
	choices := rankedShadow([]*shadowJob{older, newer, short, tied, young}, nil, now, nil, true)
	if len(choices) != 3 || choices[0].job != short || choices[1].job != tied || choices[2].job != older {
		t.Fatalf("%+v", choices)
	}
}

func TestShadowScoreBeyondTenMinutes(t *testing.T) {
	now := time.Unix(123456, 0)
	j := &shadowJob{key: shadowKey{repo: "a"}, arrival: now.Add(-3 * time.Hour), start: now.Add(time.Hour), end: now.Add(2 * time.Hour), limit: 30 * time.Minute, row: ShadowRow{SubmittedClass: "heavy"}}
	anchor := &shadowJob{key: shadowKey{repo: "b"}, arrival: now, start: now, end: now.Add(time.Minute), limit: time.Minute}
	_, err := replayShadow(context.Background(), []*shadowJob{j, anchor})
	if err != nil || j.row.Score < 55 || j.row.WindowMS != 14400000 || j.row.FailureOnlyMS != 14400000 || j.row.ShadowMS != 10800000 || j.row.ScoreOnlyMS != 10800000 {
		t.Fatalf("%+v %v", j.row, err)
	}
}
