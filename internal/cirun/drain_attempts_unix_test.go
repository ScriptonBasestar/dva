//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// fastRetrySchedule is adrSchedule with a 10ms retry_interval, so the pause
// between two admission attempts is real but short.
func fastRetrySchedule(t *testing.T) string {
	t.Helper()
	s := strings.Replace(adrSchedule, `"retry_interval": "1m"`, `"retry_interval": "10ms"`, 1)
	if s == adrSchedule {
		t.Fatal("fixture lacks retry_interval")
	}
	return writeSchedule(t, s)
}

// Outside the open window admission is several try_wait attempts with the
// retry_interval pause between them, until one is admitted or W ends.
func TestDrainAdmissionRetriesUntilAdmitted(t *testing.T) {
	d := newDrainFixture(t)
	d.opts.SchedulePath = fastRetrySchedule(t)
	d.stubRun(t, "succeeded", false)
	move := d.setClock(kst(t, "16:00"))
	acquire := drainAcquire
	var limits []time.Duration
	var at []time.Time
	drainAcquire = func(ctx context.Context, dir string, p resourceadmission.Policy, digest, class, priority string, share resourceadmission.Share) (*resourceadmission.Lease, error) {
		at = append(at, time.Now())
		if dl, ok := ctx.Deadline(); ok {
			limits = append(limits, time.Until(dl))
		}
		// W is 1m from 16:00: each refused attempt uses 25s of it.
		if n := len(at); n < 3 {
			move(kst(t, "16:00").Add(time.Duration(n) * 25 * time.Second))
			return nil, context.DeadlineExceeded
		}
		return acquire(ctx, dir, p, digest, class, priority, share)
	}
	doc := d.drain(t, context.Background())
	if len(at) != 3 || len(limits) != 3 || d.runCalls != 1 || doc.Processed.Ran != 1 {
		t.Fatalf("document = %+v, acquires %d, runs %d", doc, len(at), d.runCalls)
	}
	// try_wait bounds the first two; the third has the 10s W left.
	if limits[0] > 30*time.Second || limits[0] < 29*time.Second || limits[1] > 30*time.Second || limits[1] < 29*time.Second || limits[2] > 10*time.Second {
		t.Fatalf("attempt limits = %v", limits)
	}
	for i := 1; i < len(at); i++ {
		if gap := at[i].Sub(at[i-1]); gap < 10*time.Millisecond {
			t.Fatalf("attempt %d followed the last after %s, before retry_interval", i+1, gap)
		}
	}
	if rec := d.record(t); rec.State != RequestPass || rec.Attempts != 1 {
		t.Fatalf("record = %+v", rec)
	}
}

// Between two attempts the wait re-reads the window and the host: a refusal
// there stops the drain and returns the request to pending without a run.
func TestDrainAdmissionStopsBetweenAttempts(t *testing.T) {
	for name, tc := range map[string]struct {
		// change is applied on the second refused attempt.
		change func(move func(time.Time))
		state  string
	}{
		"host load rises": {func(func(time.Time)) {
			sampleHost = func() HostSample { return HostSample{CPUs: 8, Load5: 4} }
		}, DrainLoadHigh},
		"wall clock steps back into the focus window": {func(move func(time.Time)) {
			move(kst(t, "15:59").Add(30 * time.Second))
		}, DrainContended},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDrainFixture(t)
			d.opts.SchedulePath = fastRetrySchedule(t)
			d.stubRun(t, "succeeded", false)
			move := d.setClock(kst(t, "16:00"))
			calls := 0
			drainAcquire = func(context.Context, string, resourceadmission.Policy, string, string, string, resourceadmission.Share) (*resourceadmission.Lease, error) {
				calls++
				move(kst(t, "16:00").Add(time.Duration(calls) * 10 * time.Second))
				if calls == 2 {
					tc.change(move)
				}
				return nil, context.DeadlineExceeded
			}
			doc := d.drain(t, context.Background())
			if doc.State != tc.state || doc.ExitCode != 0 || calls != 2 || d.runCalls != 0 {
				t.Fatalf("document = %+v, acquires %d, runs %d", doc, calls, d.runCalls)
			}
			rec, last := d.lastAttempt(t)
			if rec.State != RequestPending || rec.Attempts != 0 || last.Reason != admissionReason(tc.state) || !strings.Contains(last.Detail, "while waiting for admission") {
				t.Fatalf("record = %+v", rec)
			}
		})
	}
}

// A receipt settles on the run's own result unless a cut may have ended it:
// canceled never, failed only without a canceled step; stale is written only
// after every step finished, and timed_out only by the profile deadline,
// since a watchdog cut is canceled, so both settle.
func TestDrainRunSettled(t *testing.T) {
	for _, tc := range []struct {
		status string
		step   string
		want   bool
	}{
		{"succeeded", "succeeded", true},
		{"skipped", "skipped", true},
		{"failed", "failed", true},
		{"failed", "timed_out", true},
		{"failed", "canceled", false},
		{"canceled", "canceled", false},
		{"timed_out", "timed_out", true},
		{"stale", "succeeded", true},
		{"running", "succeeded", false},
	} {
		r := Report{Status: tc.status, Steps: []StepReport{{Name: "unit", Status: tc.step}}}
		if got := drainRunSettled(r); got != tc.want {
			t.Errorf("%s with a %s step: settled %v, want %v", tc.status, tc.step, got, tc.want)
		}
	}
}

// A run that settled on its own result before the watchdog's cut landed is
// recorded by that result: the cut after the run returned is not its cause.
func TestDrainWatchdogAfterTheRunSettled(t *testing.T) {
	d := newDrainFixture(t)
	d.opts.SchedulePath = writeSchedule(t, strings.Replace(adrSchedule, `"watchdog_interval": "10s"`, `"watchdog_interval": "10ms"`, 1))
	move := d.setClock(kst(t, "03:00"))
	d.stubRun(t, "succeeded", false)
	settled := drainRun
	drainRun = func(runCtx context.Context, opts Options) (Report, error) {
		// The run is done; the clock passes B and the watchdog fires before
		// the drain stops it.
		r, err := settled(runCtx, opts)
		move(kst(t, "09:00").Add(5 * time.Second))
		select {
		case <-runCtx.Done():
		case <-time.After(10 * time.Second):
			t.Error("the watchdog did not fire past B")
		}
		return r, err
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainIdle || d.runCalls != 1 || doc.Processed.Ran != 1 {
		t.Fatalf("document = %+v", doc)
	}
	rec, last := d.lastAttempt(t)
	if rec.State != RequestPass || rec.Reason != "" || last.Mode != "" {
		t.Fatalf("record = %+v, attempt %+v", rec, last)
	}
}
