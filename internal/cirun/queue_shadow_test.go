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
	id := strings.Repeat("c", 32)
	r.State, r.Attempts, r.Receipt = RequestPass, 1, filepath.Join(dir, id+".json")
	r.FirstClaimedAt = r.RequestedAt.Add(time.Hour)
	r.FinishedAt = r.FirstClaimedAt.Add(41 * time.Second)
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
		if err != nil || len(got.Rows) != 1 || got.Rows[0].ActualMS != 3600000 || got.Rows[0].ShadowMS != 3600000 || !reflect.DeepEqual(got.Rows[0].Observed, saved.ResourceCost) {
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
		return &shadowJob{arrival: a, start: b, end: b.Add(time.Minute), success: true, limit: time.Hour, key: shadowKey{repo: repo}, row: ShadowRow{ID: id, ActualMS: b.Sub(a).Milliseconds(), Observed: &ResourceCost{1, 27, true}}}
	}
	prior := job("a", "x", 0, 0)
	early := job("b", "x", 0, 2)
	trigger := job("c", "y", 3, 10)
	backfill := job("d", "x", 4, 30)
	same := job("e", "x", 4, 40)
	cold := job("f", "z", 4, 50)
	out, err := replayShadow(context.Background(), []*shadowJob{cold, same, trigger, prior, early, backfill})
	if err != nil || early.row.Samples != 0 || backfill.row.Samples != 2 || backfill.row.Estimate.Points != 27 || backfill.row.ShadowMS != 360000 || same.row.ShadowMS != 1560000 || cold.row.ShadowMS != cold.row.ActualMS || out.Earlier != 2 || out.Later != 0 || out.ShadowMean >= out.ActualMean {
		t.Fatalf("%+v %v", out, err)
	}
	// Three simultaneous cold starts would exceed 150 points.
	x, y, z := job("x", "x", 0, 1), job("y", "y", 0, 1), job("z", "z", 0, 1)
	out, err = replayShadow(context.Background(), []*shadowJob{x, y, z})
	if err != nil || out.Later != 1 || out.ShadowP95 != 120000 {
		t.Fatalf("%+v %v", out, err)
	}
}
