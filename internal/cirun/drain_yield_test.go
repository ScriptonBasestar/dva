//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDrainYieldAtBoundary(t *testing.T) {
	for _, dry := range []bool{false, true} {
		d := newDrainFixture(t)
		d.opts.YieldAt = queueNow()
		d.opts.DryRun = dry
		doc := d.drain(t, context.Background())
		if doc.State != DrainDeferred || doc.ExitCode != 0 || !strings.Contains(doc.Detail, "yield_at") || len(doc.Candidates) != 0 {
			t.Fatalf("dry=%v: %+v", dry, doc)
		}
		if got := d.record(t); got.State != RequestPending || got.Attempts != 0 || len(got.DrainAttempts) != 0 {
			t.Fatalf("changed request: %+v", got)
		}
	}
}

func TestDrainYieldPreservesRunningResult(t *testing.T) {
	d := newDrainFixture(t)
	d.opts.YieldAt = queueNow().Add(time.Minute)
	d.stubRun(t, "succeeded", false)
	run := drainRun
	drainRun = func(ctx context.Context, opts Options) (Report, error) {
		queueNow = func() time.Time { return d.opts.YieldAt }
		return run(ctx, opts)
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainDeferred || doc.Processed.Ran != 1 || d.record(t).State != RequestPass {
		t.Fatalf("completed request: %+v", doc)
	}
}

func TestDrainYieldDuringRecheck(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	d.opts.YieldAt = queueNow().Add(time.Minute)
	sampleHost = func() HostSample {
		if d.record(t).State == RequestRunning {
			queueNow = func() time.Time { return d.opts.YieldAt }
		}
		return idleHost
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainDeferred || d.runCalls != 0 || len(d.treeEntries(t)) != 0 {
		t.Fatalf("late start or retained tree: %+v", doc)
	}
	if r := d.record(t); r.State != RequestPending || r.LeaseClaim != "" || r.Attempts != 0 {
		t.Fatalf("request was not restored: %+v", r)
	}
}

func TestDrainFitBeforeYield(t *testing.T) {
	now := kst(t, "03:00")
	d := drainer{sched: mustSchedule(t, adrSchedule), opts: DrainOptions{FitBeforeYield: true, YieldAt: now.Add(125 * time.Second)}}
	for _, heavy := range []bool{true, false} {
		for _, timeout := range []time.Duration{time.Minute + time.Nanosecond, time.Minute, 30 * time.Second} {
			p, err := d.pick(now, heavy, heavyLimits(timeout), idleHost)
			if err != nil {
				t.Fatal(err)
			}
			if timeout > time.Minute {
				if p.Start || p.Reason != reasonYieldFit {
					t.Fatalf("over budget: %+v", p)
				}
				continue
			}
			if !p.Start || p.Wait < time.Minute || !p.Deadline.Equal(now.Add(p.Wait)) || p.Deadline.Add(p.Remaining).After(d.opts.YieldAt) {
				t.Fatalf("fit: %+v", p)
			}
		}
	}
}

func TestDrainYieldFitHoldsWithoutAttempt(t *testing.T) {
	for _, dry := range []bool{true, false} {
		d := newDrainFixture(t)
		d.opts.FitBeforeYield = true
		d.opts.DryRun = dry
		d.opts.YieldAt = queueNow().Add(time.Minute)
		doc := d.drain(t, context.Background())
		if doc.State != DrainDeferred || doc.Processed.Ran != 0 {
			t.Fatalf("dry=%v: %+v", dry, doc)
		}
		if dry {
			if len(doc.Candidates) != 1 || doc.Candidates[0].Decision != reasonYieldFit {
				t.Fatalf("dry candidates: %+v", doc)
			}
		} else if doc.HoldReasons[reasonYieldFit] != 1 {
			t.Fatalf("holds: %+v", doc)
		}
		if got := d.record(t); got.State != RequestPending || got.Attempts != 0 || len(d.treeEntries(t)) != 0 {
			t.Fatalf("changed request: %+v", got)
		}
	}
}

func TestDrainFitLostDuringRecheck(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	d.opts.FitBeforeYield = true
	d.opts.YieldAt = queueNow().Add(time.Hour)
	sampleHost = func() HostSample {
		if d.record(t).State == RequestRunning {
			queueNow = func() time.Time { return d.opts.YieldAt.Add(-time.Second) }
		}
		return idleHost
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainDeferred || d.runCalls != 0 || len(d.treeEntries(t)) != 0 {
		t.Fatalf("late start: %+v", doc)
	}
	if r := d.record(t); r.State != RequestPending || r.LeaseClaim != "" || r.Attempts != 0 {
		t.Fatalf("request not restored: %+v", r)
	}
}
