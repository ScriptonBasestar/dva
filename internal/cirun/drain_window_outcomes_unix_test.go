//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// setClock replaces the fixture's fixed clock with one the test moves.
func (d *drainFixture) setClock(at time.Time) func(time.Time) {
	var c atomic.Pointer[time.Time]
	c.Store(&at)
	queueNow = func() time.Time { return *c.Load() }
	return func(n time.Time) { c.Store(&n) }
}

func (d *drainFixture) lastAttempt(t *testing.T) (QueueRequestRecord, DrainAttempt) {
	t.Helper()
	rec := d.record(t)
	if len(rec.DrainAttempts) == 0 {
		t.Fatalf("no drain attempt recorded: %+v", rec)
	}
	return rec, rec.DrainAttempts[len(rec.DrainAttempts)-1]
}

// The watchdog cuts a heavy run at B. Cut after a step started it is unknown
// window_boundary, counted, with the window on the attempt line; cut before
// the first step it returns to pending as contended.
func TestDrainWatchdogCutsAtTheFocusWindow(t *testing.T) {
	for _, started := range []bool{true, false} {
		t.Run(fmt.Sprintf("step started %v", started), func(t *testing.T) {
			d := newDrainFixture(t)
			d.opts.SchedulePath = writeSchedule(t, strings.Replace(adrSchedule, `"watchdog_interval": "10s"`, `"watchdog_interval": "10ms"`, 1))
			move := d.setClock(kst(t, "03:00"))
			if _, err := d.store.update(d.rec.ID, func(r *QueueRequestRecord) error { r.Attempts = 2; return nil }); err != nil {
				t.Fatal(err)
			}
			step := StepReport{Name: "unit", Status: "canceled"}
			if started {
				step.StartedAt = time.Now()
			} else {
				step.Status = "pending"
			}
			drainRun = func(runCtx context.Context, opts Options) (Report, error) {
				d.runCalls++
				move(kst(t, "09:00").Add(5 * time.Second))
				select {
				case <-runCtx.Done():
				case <-time.After(10 * time.Second):
					t.Error("the watchdog did not cut the heavy run past B")
				}
				r := Report{ID: "0123456789abcdef0123456789abcdef", Profile: opts.ProfileName, Status: "canceled", Steps: []StepReport{step}}
				r.Attestation.Commit = d.rec.Head
				writeIntakeFile(t, filepath.Join(opts.StateDir, r.ID+".json"), "{}\n")
				return r, context.Cause(runCtx)
			}
			doc := d.drain(t, context.Background())
			rec, last := d.lastAttempt(t)
			if last.Mode != modeFocus {
				t.Fatalf("attempt mode = %q, want %s", last.Mode, modeFocus)
			}
			if started {
				if doc.State != DrainIdle || d.runCalls != 1 {
					t.Fatalf("document = %+v", doc)
				}
				if rec.State != RequestUnknown || rec.Attempts != 3 || rec.Reason != ReasonWindowBoundary || last.Reason != ReasonWindowBoundary {
					t.Fatalf("record = %+v", rec)
				}
				return
			}
			if doc.State != DrainContended || doc.ExitCode != 0 {
				t.Fatalf("document = %+v", doc)
			}
			if rec.State != RequestPending || rec.Attempts != 2 || last.Reason != ReasonContended {
				t.Fatalf("record = %+v", rec)
			}
		})
	}
}

// A heavy profile longer than every room in the next seven days (18h against
// the 17h KST night) passes the filter and ends at 4.3 as skipped
// exceeds_window, not held: the drain stops idle without running it.
func TestDrainExceedsWindowIsSkipped(t *testing.T) {
	long := strings.Replace(intakeConfig, "timeout: 1m\n      admission:", "timeout: 18h\n      admission:", 1)
	if long == intakeConfig {
		t.Fatal("fixture lacks the heavy profile timeout")
	}
	d := newDrainFixtureWith(t, map[string]string{config.FileName: long})
	d.stubRun(t, "succeeded", false)
	doc := d.drain(t, context.Background())
	if doc.State != DrainIdle || doc.Processed.Skipped != 1 || d.runCalls != 0 {
		t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
	}
	if rec := d.record(t); rec.State != RequestSkipped || rec.Reason != ReasonExceedsWindow || rec.Attempts != 0 {
		t.Fatalf("record = %+v", rec)
	}
	for _, e := range d.treeEntries(t) {
		if e.IsDir() {
			t.Fatalf("tree %s left after exceeds_window", e.Name())
		}
	}
}

// The re-check after admission is Gate with R: a host refusal returns the
// request as load_high, a run that would reach B as contended; neither runs.
func TestDrainRecheckAfterAdmission(t *testing.T) {
	for name, tc := range map[string]struct {
		at     string
		host   HostSample
		state  string
		detail string
	}{
		"swap":          {"03:00", HostSample{CPUs: 8, SwapUsed: 8589934592}, DrainLoadHigh, "swap used"},
		"run reaches B": {"08:59", idleHost, DrainContended, "focus window"},
		"focus begins":  {"09:00", idleHost, DrainContended, "focus window"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDrainFixture(t)
			d.stubRun(t, "succeeded", false)
			move := d.setClock(kst(t, "03:00"))
			acquire := drainAcquire
			drainAcquire = func(ctx context.Context, dir string, p resourceadmission.Policy, digest, class, priority string, share resourceadmission.Share) (*resourceadmission.Lease, error) {
				lease, err := acquire(ctx, dir, p, digest, class, priority, share)
				move(kst(t, tc.at))
				sampleHost = func() HostSample { return tc.host }
				return lease, err
			}
			doc := d.drain(t, context.Background())
			if doc.State != tc.state || doc.ExitCode != 0 || d.runCalls != 0 {
				t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
			}
			rec, last := d.lastAttempt(t)
			if rec.State != RequestPending || rec.Attempts != 0 || last.Reason != admissionReason(tc.state) || !strings.Contains(last.Detail, tc.detail) {
				t.Fatalf("record = %+v", rec)
			}
			for _, e := range d.treeEntries(t) {
				if e.IsDir() {
					t.Fatalf("tree %s left after the re-check", e.Name())
				}
			}
		})
	}
}

// Admission waits W from the pick. In an open window a heavy job's W reaches
// B − R in one acquire; elsewhere attempts stop contended at the deadline.
func TestDrainAdmissionWaitLimit(t *testing.T) {
	t.Run("open window", func(t *testing.T) {
		d := newDrainFixture(t)
		d.stubRun(t, "succeeded", false)
		calls := 0
		var limit time.Duration
		drainAcquire = func(ctx context.Context, _ string, _ resourceadmission.Policy, _, _, _ string, _ resourceadmission.Share) (*resourceadmission.Lease, error) {
			calls++
			if dl, ok := ctx.Deadline(); ok {
				limit = time.Until(dl)
			}
			return nil, context.DeadlineExceeded
		}
		doc := d.drain(t, context.Background())
		// L = 1m15s, R = 1m5s: W = 6h − 1m5s from 03:00.
		if doc.State != DrainContended || calls != 1 || limit < 5*time.Hour+58*time.Minute || limit > 5*time.Hour+59*time.Minute {
			t.Fatalf("document = %+v, acquires %d, limit %s", doc, calls, limit)
		}
		if _, last := d.lastAttempt(t); last.Reason != ReasonContended || !strings.Contains(last.Detail, "no admission within 5h58m55s") {
			t.Fatalf("attempt = %+v", last)
		}
	})
	t.Run("load window", func(t *testing.T) {
		d := newDrainFixture(t)
		d.stubRun(t, "succeeded", false)
		move := d.setClock(kst(t, "16:00"))
		calls := 0
		drainAcquire = func(ctx context.Context, _ string, _ resourceadmission.Policy, _, _, _ string, _ resourceadmission.Share) (*resourceadmission.Lease, error) {
			calls++
			if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > 30*time.Second {
				t.Errorf("an attempt waited past try_wait: %v %v", dl, ok)
			}
			move(kst(t, "16:02"))
			return nil, context.DeadlineExceeded
		}
		doc := d.drain(t, context.Background())
		if doc.State != DrainContended || calls != 1 || d.runCalls != 0 {
			t.Fatalf("document = %+v, acquires %d", doc, calls)
		}
		if rec, last := d.lastAttempt(t); rec.State != RequestPending || last.Reason != ReasonContended || !strings.Contains(last.Detail, "no admission within 1m0s") {
			t.Fatalf("record = %+v", rec)
		}
	})
}

// The per-outcome request state («결과 대응»).
func TestDrainRunResult(t *testing.T) {
	receipts := t.TempDir()
	d := &drainer{receipts: receipts}
	const id = "0123456789abcdef0123456789abcdef"
	writeIntakeFile(t, filepath.Join(receipts, id+".json"), "{}\n")
	started := time.Now()
	step := func(status string, launch bool) StepReport {
		return StepReport{Name: "unit", Status: status, StartedAt: started, LaunchFailed: launch}
	}
	runErr := errors.New("step unit failed")
	for _, tc := range []struct {
		name    string
		report  Report
		err     error
		state   string
		reason  string
		counted bool
		receipt bool
		detail  string
	}{
		{"succeeded", Report{ID: id, Status: "succeeded"}, nil, RequestPass, "", true, true, ""},
		{"a step failed", Report{ID: id, Status: "failed", Steps: []StepReport{step("failed", false)}}, runErr, RequestFail, "", true, true, ""},
		{"a step timed out", Report{ID: id, Status: "failed", Steps: []StepReport{step("timed_out", false)}}, runErr, RequestFail, "", true, true, ""},
		{"a launch and a real failure", Report{ID: id, Status: "failed", Steps: []StepReport{step("failed", true), step("failed", false)}}, runErr, RequestFail, "", true, true, ""},
		{"only launch failures", Report{ID: id, Status: "failed", Steps: []StepReport{step("timed_out", true), step("skipped", false)}}, runErr, RequestUnknown, ReasonLaunchFailed, true, true, ""},
		{"no failing step", Report{ID: id, Status: "failed", Steps: []StepReport{step("succeeded", false)}}, runErr, RequestUnknown, "failed", true, true, runErr.Error()},
		{"skipped", Report{ID: id, Status: "skipped", SkipReason: "no_changes"}, nil, RequestSkipped, "no_changes", false, true, ""},
		{"skipped without a reason", Report{ID: id, Status: "skipped"}, nil, RequestSkipped, "skipped", false, true, ""},
		{"timed out", Report{ID: id, Status: "timed_out"}, nil, RequestUnknown, "timed_out", true, true, ""},
		{"parallel timeout", Report{ID: id, Status: "timed_out", Steps: []StepReport{
			{Name: "lint", Status: "succeeded"},
			{Name: "affected", Status: "timed_out", Duration: 4 * time.Minute, Error: "private output"},
			{Name: "tools", Status: "timed_out", Duration: 3*time.Minute + time.Second},
			{Name: "later", Status: "skipped"},
		}}, nil, RequestUnknown, "timed_out", true, true, `profile deadline; timed-out steps: "affected" (4m0s), "tools" (3m1s)`},
		{"stale", Report{ID: id, Status: "stale"}, nil, RequestUnknown, "stale", true, true, "CI evidence became stale; inspect the run receipt before retrying"},
		{"stale inputs", Report{ID: id, Status: "stale", Error: "ci inputs changed during run"}, nil, RequestUnknown, "stale", true, true, "CI inputs changed during execution; inspect generated or modified tracked and unignored files before retrying"},
		{"stale identity", Report{ID: id, Status: "stale", Error: "CI identity changed during execution: private path"}, nil, RequestUnknown, "stale", true, true, "CI source identity changed during execution; inspect the checkout and comparison references before retrying"},
		{"stale private error", Report{ID: id, Status: "stale", Error: "private path"}, nil, RequestUnknown, "stale", true, true, "CI evidence became stale; inspect the run receipt before retrying"},
		{"canceled", Report{ID: id, Status: "canceled"}, context.Canceled, RequestUnknown, "canceled", true, true, ""},
		{"no receipt", Report{}, runErr, RequestUnknown, runErr.Error(), true, false, ""},
	} {
		res := d.runResult(tc.report, tc.err, drainNote{})
		if res.State != tc.state || res.Reason != tc.reason || res.Counted != tc.counted || (res.Receipt != "") != tc.receipt || res.Note.Detail != tc.detail {
			t.Errorf("%s: result = %+v, want %s %q counted %v receipt %v detail %q", tc.name, res, tc.state, tc.reason, tc.counted, tc.receipt, tc.detail)
		}
	}
}

// A failure before the process started keeps the wrapped text and chain and
// is the one error a step reports as launch_failed.
func TestLaunchFailedErrorKeepsTheText(t *testing.T) {
	cause := context.DeadlineExceeded
	err := fmt.Errorf("start step: %w", &launchFailedError{err: fmt.Errorf("record process launch on resource lease: %w", cause)})
	if err.Error() != "start step: record process launch on resource lease: "+cause.Error() || !errors.Is(err, cause) {
		t.Fatalf("error = %v", err)
	}
	if _, ok := errors.AsType[*launchFailedError](err); !ok {
		t.Fatal("the launch failure is not found in the chain")
	}
	if _, ok := errors.AsType[*launchFailedError](errors.New("exit status 1")); ok {
		t.Fatal("an exit status is a launch failure")
	}
}

// The loop stop and the pick share one Gate: light work in a focus window
// does not stop the loop, and the host does in every window.
func TestHostOverloadedIsGate(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	for _, tc := range []struct {
		at   string
		host HostSample
		want bool
	}{
		{"10:00", idleHost, false},
		{"03:00", HostSample{CPUs: 8, SwapUsed: 8589934592}, true},
		{"16:30", HostSample{CPUs: 8, Load5: 4}, true},
		{"03:00", HostSample{CPUs: 8, Load5: 4}, false},
		{"03:00", HostSample{Err: errors.New("no sample")}, true},
	} {
		gate := HostGate(s, kst(t, tc.at), tc.host)
		if !gate.Start != tc.want || (gate.Reason != "") != tc.want {
			t.Errorf("%s %+v: host gate = %+v, want overloaded %v", tc.at, tc.host, gate, tc.want)
		}
	}
}
