//go:build darwin || linux

package cirun

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func TestShadowReceipt(t *testing.T) {
	s := newTestStore(t)
	dir := filepath.Join(filepath.Dir(s.Dir), "ci")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	sub, err := s.submit(testRecord("key"), false)
	if err != nil {
		t.Fatal(err)
	}
	r := sub.Record
	r.Estimate.Class = "heavy"
	r.DrainEstimate = &RequestEstimate{Class: "light"}
	id := strings.Repeat("c", 32)
	r.State, r.Attempts, r.Receipt = RequestPass, 1, filepath.Join(dir, id+".json")
	r.FirstClaimedAt = r.RequestedAt.Add(time.Hour)
	last := r.FirstClaimedAt.Add(2 * time.Hour)
	r.DrainAttempts = []DrainAttempt{{At: r.FirstClaimedAt, Reason: RequestRunning}, {At: r.FirstClaimedAt.Add(time.Minute), Reason: "load"}, {At: last, Reason: RequestRunning}}
	r.FinishedAt = last.Add(41 * time.Second)
	lock, err := s.lock(true)
	if err != nil {
		t.Fatal(err)
	}
	err = s.writeRecord(r)
	releaseStoreLock(lock)
	if err != nil {
		t.Fatal(err)
	}
	rss := int64(95 << 20)
	usage := &OSWaitResources{CollectionStatus: "available", UserCPU: "29s", SystemCPU: "520ms", PeakRSSBytes: &rss}
	rep := Report{ID: id, Status: "succeeded", Profile: r.Profile, Root: "/temporary-drain", Request: &RequestObservation{ID: r.ID, Root: r.Root, Head: r.Head, Base: r.Base, Attempt: 1}, Duration: 41 * time.Second, FinishedAt: r.FinishedAt, Steps: []StepReport{{Status: "succeeded", OSWaitResources: usage}}}
	check := func(measured bool) {
		t.Helper()
		if err := writeReport(dir, rep); err != nil {
			t.Fatal(err)
		}
		saved, err := readResultReceipt(dir, r.Receipt)
		if err != nil || saved.ResourceCost == nil || saved.ResourceCost.Measured != measured || measured && saved.ResourceCost.Points != 27 || rep.ResourceCost != nil {
			t.Fatalf("cost %+v %v", saved.ResourceCost, err)
		}
		before, err := s.List(true)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(r.Receipt)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.QueueShadow(context.Background())
		if err != nil || len(got.Rows) != 1 || got.Rows[0].Class != "light" || got.Rows[0].SubmittedClass != "heavy" || got.Rows[0].FirstWaitMS != 3600000 || got.Rows[0].RuntimeMS != 41000 || got.Rows[0].ActualMS != 10800000 || got.Rows[0].ShadowMS != 10800000 || !reflect.DeepEqual(got.Rows[0].Observed, saved.ResourceCost) {
			t.Fatalf("%+v %v", got, err)
		}
		after, err := s.List(true)
		if err != nil || !reflect.DeepEqual(before, after) {
			t.Fatalf("queue changed %v", err)
		}
		again, err := os.ReadFile(r.Receipt)
		if err != nil || string(again) != string(data) {
			t.Fatal("receipt changed")
		}
	}
	check(true)
	usage.UserCPU = "invalid"
	check(false)
	rep.Request.Head = strings.Repeat("d", 40)
	if err := writeReport(dir, rep); err != nil {
		t.Fatal(err)
	}
	got, err := s.QueueShadow(context.Background())
	if err != nil || got.Missing != 1 || got.Excluded != 1 || len(got.Rows) != 0 {
		t.Fatalf("unbound %+v %v", got, err)
	}
}

func TestShadowReplay(t *testing.T) {
	base := time.Unix(1000, 0)
	job := func(id, repo string, arrival, start int) *shadowJob {
		a := base.Add(time.Duration(arrival) * time.Minute)
		b := base.Add(time.Duration(start) * time.Minute)
		return &shadowJob{arrival: a, start: b, end: b.Add(time.Minute), success: true, limit: time.Hour, key: shadowKey{repo: repo}, row: ShadowRow{SubmittedClass: "heavy", ID: id, ActualMS: b.Sub(a).Milliseconds(), Observed: &ResourceCost{1, 27, true}}}
	}
	prior := job("a", "x", 0, 0)
	early := job("b", "x", 0, 2)
	trigger := job("c", "y", 3, 20)
	backfill := job("d", "x", 4, 30)
	same := job("e", "x", 4, 40)
	cold := job("f", "z", 4, 50)
	out, err := replayShadow(context.Background(), []*shadowJob{cold, same, trigger, prior, early, backfill})
	if err != nil || early.row.Samples != 0 || backfill.row.Samples != 2 || backfill.row.Estimate.Points != 27 || backfill.row.ShadowMS != 960000 || same.row.ShadowMS != 1560000 || cold.row.ShadowMS != cold.row.ActualMS || out.Earlier != 2 || out.Later != 0 || out.ShadowMean >= out.ActualMean {
		t.Fatalf("%+v %v", out, err)
	}
	// Three simultaneous cold starts would exceed 150 points.
	x, y, z := job("x", "x", 0, 1), job("y", "y", 0, 1), job("z", "z", 0, 1)
	out, err = replayShadow(context.Background(), []*shadowJob{x, y, z})
	if err != nil || out.Later != 1 || out.ShadowP95 != 120000 {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestShadowPeerCosts(t *testing.T) {
	base := time.Unix(1000, 0)
	var jobs []*shadowJob
	for i := range 8 {
		a := base.Add(time.Duration(i) * time.Minute)
		j := &shadowJob{key: shadowKey{repo: time.Duration(i).String(), profile: "integrate"}, arrival: a, start: a, end: a.Add(time.Second), limit: time.Hour, bounds: ProfileLimits{Timeout: time.Hour}, success: true, row: ShadowRow{SubmittedClass: "heavy", Class: "light", Observed: &ResourceCost{1, 20 + i, true}}}
		jobs = append(jobs, j)
	}
	jobs[7].row.Class = "heavy"
	jobs[0].success = false
	jobs[1].end = jobs[7].arrival.Add(time.Second)
	predictShadow(jobs)
	if jobs[6].row.Source != "timeout" || jobs[7].row.Source != "profile_timeout" || jobs[7].row.PeerSamples != 5 || jobs[7].row.Estimate.Points != 24 || jobs[7].row.PriorPoints != 68 || jobs[7].limit != time.Hour {
		t.Fatalf("%+v %+v", jobs[6].row, jobs[7].row)
	}
}

func TestShadowGateRecording(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	at := kst(t, "08:59")
	d := drainer{sched: s, host: HostSample{CPUs: 4, Load5: 0.5, pressureReason: func() string { t.Fatal("second pressure probe"); return "" }}, observer: &drainObserver{events: make(chan resourceadmission.DrainEvent, 1)}}
	d.observeWindow(at, GateDecision{Mode: modeLoad, Start: true})
	event := <-d.observer.events
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := resourceadmission.RecordDrain(dir, event, nil); err != nil {
		t.Fatal(err)
	}
	hours, err := resourceadmission.Observations(context.Background(), dir, at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	a, b, c := &shadowJob{start: at.Add(-time.Second)}, &shadowJob{start: at.Add(time.Second)}, &shadowJob{start: at.Add(31 * time.Second)}
	coverage := matchShadowWindows(hours, []*shadowJob{a, b, c})
	if coverage.Decisions != 1 || coverage.Missing != 2 || b.row.Window == nil || a.row.Window != nil || c.row.Window != nil {
		t.Fatalf("%+v", coverage)
	}
	candidate := &shadowJob{row: ShadowRow{SubmittedClass: "heavy", Class: "light"}, bounds: ProfileLimits{Timeout: time.Minute, WaitTimeout: time.Minute}}
	if !b.row.Window.blocks(b.start, candidate) {
		t.Fatal("crosses focus")
	}
	candidate.bounds = ProfileLimits{Timeout: time.Second, WaitTimeout: time.Second}
	if b.row.Window.blocks(b.start, candidate) {
		t.Fatal("fits before focus")
	}
	b.row.Window.Window.Load = 1
	if !b.row.Window.blocks(b.start, candidate) {
		t.Fatal("heavy load threshold equality")
	}
	candidate.row.Class = "heavy"
	if !b.row.Window.blocks(b.start, candidate) {
		t.Fatal("later class changed the window decision")
	}
	candidate.row.SubmittedClass = "light"
	if b.row.Window.blocks(b.start, candidate) {
		t.Fatal("recorded light gate allowed")
	}
}

func TestShadowWindowVetoOnlyBackfill(t *testing.T) {
	at := time.Unix(1000, 0)
	makeJob := func(repo string, delay time.Duration) *shadowJob {
		return &shadowJob{key: shadowKey{repo: repo}, arrival: at, start: at.Add(delay), end: at.Add(delay + time.Minute), limit: time.Minute, row: ShadowRow{SubmittedClass: "light", ActualMS: delay.Milliseconds()}}
	}
	a, b := makeJob("a", 18*time.Minute), makeJob("b", 20*time.Minute)
	c := matchShadowWindows([]resourceadmission.Hour{{Drain: &resourceadmission.DrainStats{Samples: []resourceadmission.IdleSample{{At: a.start, Current: "load"}}}}}, []*shadowJob{a, b})
	_, err := replayShadow(context.Background(), []*shadowJob{a, b})
	if err != nil || c.Legacy != 1 || a.row.ShadowMS != a.row.ActualMS || b.row.ShadowMS != b.row.ActualMS || b.row.CostOnlyMS != a.row.ActualMS || b.row.PriorMS != a.row.ActualMS {
		t.Fatalf("%+v %v", b.row, err)
	}
}

func TestShadowSubmissionClassOnly(t *testing.T) {
	for _, tc := range []struct {
		submitted, actual string
		want              int64
	}{
		{"heavy", "light", 1200000}, {"heavy", "heavy", 1200000}, {"light", "heavy", 1080000}, {"", "light", 1200000},
	} {
		at := time.Unix(1000, 0)
		anchor := &shadowJob{key: shadowKey{repo: "anchor"}, arrival: at, start: at.Add(18 * time.Minute), end: at.Add(19 * time.Minute), limit: time.Minute, row: ShadowRow{Window: &shadowTick{Gate: "start", Window: &resourceadmission.DrainWindow{Mode: modeFocus}}}}
		candidate := &shadowJob{key: shadowKey{repo: "candidate"}, arrival: at, start: at.Add(20 * time.Minute), end: at.Add(21 * time.Minute), limit: time.Minute, row: ShadowRow{SubmittedClass: tc.submitted, Class: tc.actual}}
		_, err := replayShadow(context.Background(), []*shadowJob{anchor, candidate})
		if err != nil || candidate.row.ShadowMS != tc.want || candidate.row.PriorMS != 1080000 {
			t.Fatalf("%+v %+v %v", tc, candidate.row, err)
		}
	}
}
