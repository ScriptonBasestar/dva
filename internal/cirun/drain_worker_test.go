//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDrainWorkerReplacement(t *testing.T) {
	for _, phase := range []string{"before", "claimed", "running"} {
		t.Run(phase, func(t *testing.T) {
			d := newDrainFixture(t)
			d.stubRun(t, "succeeded", false)
			path := filepath.Join(t.TempDir(), "worker")
			replace := func() {
				if err := os.WriteFile(path+".next", []byte("worker"), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".next", path); err != nil {
					t.Fatal(err)
				}
			}
			replace()
			d.opts.worker = watchWorker(path)
			child := (&drainer{opts: d.opts}).lightWorker()
			if child.yieldDue() {
				t.Fatal("unchanged worker yielded")
			}
			switch phase {
			case "before":
				replace()
				if !child.yieldDue() {
					t.Fatal("companion missed replacement")
				}
			case "claimed":
				sampleHost = func() HostSample {
					if d.record(t).State == RequestRunning {
						replace()
					}
					return idleHost
				}
			case "running":
				run := drainRun
				drainRun = func(ctx context.Context, opts Options) (Report, error) {
					replace()
					return run(ctx, opts)
				}
			}
			doc := d.drain(t, t.Context())
			if doc.State != DrainDeferred || !strings.Contains(doc.Detail, "worker_changed") || len(d.treeEntries(t)) != 0 {
				t.Fatalf("handoff: %+v", doc)
			}
			r := d.record(t)
			if phase == "running" {
				if r.State != RequestPass || doc.Processed.Ran != 1 {
					t.Fatalf("lost result: %+v", r)
				}
			} else if d.runCalls != 0 || r.State != RequestPending || r.Attempts != 0 || r.LeaseClaim != "" {
				t.Fatalf("lost pending request: %+v", r)
			}
		})
	}
}

func TestArrivalWatch(t *testing.T) {
	dir := t.TempDir()
	var w arrivalWatch
	now := time.Now()
	if !w.due(dir, now) || w.due(dir, now.Add(time.Second)) {
		t.Fatal("unexpected idle scan")
	}
	changed := now.Add(-time.Hour)
	if err := os.Chtimes(dir, changed, changed); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Second)
	if !w.due(dir, now) || w.due(dir, now.Add(queueRescan-time.Second)) || !w.due(dir, now.Add(queueRescan)) {
		t.Fatal("expected immediate wake and periodic fallback")
	}
}
