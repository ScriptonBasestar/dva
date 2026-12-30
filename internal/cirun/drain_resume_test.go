//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func TestDrainResumesSlowScanAcrossInvocations(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	ids := []string{d.rec.ID}
	for range 2 {
		other := newIntakeFixture(t, nil)
		ids = append(ids, d.recorded(t, IntakeRequest{Dir: other.root}).ID)
	}
	now := kst(t, "16:30")
	queueNow = func() time.Time { return now }
	for turn := range 3 {
		samples := 0
		sampleHost = func() HostSample {
			samples++
			if samples == 1 {
				return idleHost
			}
			now = now.Add(scanSlice)
			return HostSample{CPUs: 8, Load5: 8}
		}
		doc := d.drain(t, t.Context())
		if doc.State != DrainDeferred || doc.Processed.Held != 1 || doc.HoldReasons["load"] != 1 || d.runCalls != 0 {
			t.Fatalf("turn %d: %+v", turn, doc)
		}
		cursor := drainer{paths: d.paths}
		if err := cursor.readScan(); err != nil || len(cursor.scanTail) != 2-turn {
			t.Fatalf("turn %d: tail=%v err=%v", turn, cursor.scanTail, err)
		}
		for _, id := range ids {
			r, err := d.store.Get(id)
			if err != nil || r.State != RequestPending || r.Attempts != 0 || r.LeaseClaim != "" {
				t.Fatalf("unexpected claim: %+v %v", r, err)
			}
			if cursor.scanTail[id] {
				if len(r.DrainAttempts) != 0 {
					t.Fatalf("unseen request changed: %+v", r)
				}
			} else if len(r.DrainAttempts) != 1 || r.DrainAttempts[0].Count > 1 {
				t.Fatalf("request not visited exactly once: %+v", r)
			}
		}
	}
}

func TestDrainCursorRechecksCurrentQueue(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	if err := makeDrainDirs(d.paths); err != nil {
		t.Fatal(err)
	}
	cursor := drainer{paths: d.paths}
	stale := QueueRequestRecord{ID: "20261230T000000Z-ffffffff"}
	if err := cursor.saveScan([]QueueRequestRecord{stale}); err != nil {
		t.Fatal(err)
	}
	d.opts.DryRun = true
	if doc := d.drain(t, t.Context()); doc.State != DrainReady {
		t.Fatal(doc)
	}
	if err := cursor.readScan(); err != nil || !cursor.scanTail[stale.ID] {
		t.Fatalf("dry run changed cursor: %v", err)
	}
	d.opts.DryRun = false
	if doc := d.drain(t, t.Context()); doc.Processed.Ran != 1 || d.record(t).State != RequestPass {
		t.Fatal(doc)
	}
	if _, err := os.Stat(cursor.scanPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale cursor: %v", err)
	}
}

func TestScanRejectsMalformedState(t *testing.T) {
	d := drainer{paths: drainPaths{Drain: t.TempDir()}}
	id := "20261230T000000Z-ffffffff"
	for _, data := range []string{"", "../bad\n", id, id + "\n" + id + "\n"} {
		if err := os.WriteFile(d.scanPath(), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if err := d.readScan(); err == nil {
			t.Fatalf("accepted %q", data)
		}
	}
}

func TestDrainTurnBudgetPreservesResult(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	run := drainRun
	other := newIntakeFixture(t, nil)
	start := queueNow()
	var elapsed atomic.Bool
	queueNow = func() time.Time {
		if elapsed.Load() {
			return start.Add(drainTurnBudget)
		}
		return start
	}
	drainRun = func(ctx context.Context, opts Options) (Report, error) {
		d.recorded(t, IntakeRequest{Dir: other.root})
		elapsed.Store(true)
		return run(ctx, opts)
	}
	doc := d.drain(t, t.Context())
	if doc.State != DrainDeferred || doc.Processed.Ran != 1 || d.record(t).State != RequestPass {
		t.Fatalf("completed request: %+v", doc)
	}
}

func TestResumeSeesLightOutsideSavedSweep(t *testing.T) {
	now := kst(t, "10:00")
	s := mustSchedule(t, adrSchedule).ForAsyncDrain()
	s.FocusHeavyWorkers = 1
	heavy := "20261230T000000Z-aaaaaaaa"
	light := "20261230T000001Z-bbbbbbbb"
	d := drainer{paths: drainPaths{Drain: t.TempDir()}, sched: s, scanTail: map[string]bool{heavy: true}}
	rows := []QueueRequestRecord{
		{ID: heavy, State: RequestPending, RequestedAt: now.Add(-time.Hour), Estimate: RequestEstimate{Class: "heavy"}},
		{ID: light, State: RequestPending, RequestedAt: now.Add(-time.Minute), Estimate: RequestEstimate{Class: "light"}},
	}
	got := d.pendingTurn(t.Context(), rows, now.Add(-24*time.Hour), now, HostSample{CPUs: 4, Load5: 1})
	if len(got) != 2 || got[0].ID != light || got[1].ID != heavy {
		t.Fatalf("light hidden: %+v", got)
	}
	if err := d.saveScan(got); err != nil {
		t.Fatal(err)
	}
	saved := drainer{paths: d.paths}
	if err := saved.readScan(); err != nil || len(saved.scanTail) != 1 || !saved.scanTail[heavy] {
		t.Fatalf("checkpoint grew: %+v %v", saved.scanTail, err)
	}
}

func TestTurnExpiresDuringHostSample(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	now := kst(t, "16:30")
	queueNow = func() time.Time { return now }
	sampleHost = func() HostSample { now = now.Add(drainTurnBudget); return idleHost }
	doc := d.drain(t, t.Context())
	if doc.State != DrainDeferred || doc.Detail != errTurnEnd.Error() || d.runCalls != 0 || len(d.record(t).DrainAttempts) != 0 {
		t.Fatalf("late candidate: %+v", doc)
	}
}
