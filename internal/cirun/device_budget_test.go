//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestDirectBudgetPlan(t *testing.T) {
	if !pressureSupported() {
		t.Skip("requires managed host")
	}
	t.Setenv("DVA_RESOURCE_POLICY", "policy")
	p := config.CIProfile{Timeout: "2m"}
	if d := DirectPlan("commit", p); d.Wait != "5m" || d.Execution != "2m" || d.Total != "7m0s" {
		t.Fatal(d)
	}
	p.Admission = &config.CIAdmission{Class: "light", WaitTimeout: "2m"}
	if d := DirectPlan("dev", p); d.Wait != "2m" || d.Execution != "2m" || d.Total != "4m0s" {
		t.Fatal(d)
	}
	if d := DirectPlan("full", p); d.Wait != "" || d.Execution != "" || d.Total != "2m" {
		t.Fatal(d)
	}
	push := config.CIProfile{Timeout: "55s"}
	for _, name := range []string{"push", "push.selection.0123456789abcdef0123456789abcdef"} {
		if d := DirectPlan(name, push); d.Wait != "5m" || d.Execution != "55s" || d.Total != "5m55s" {
			t.Fatal(d)
		}
	}
	push.Admission = p.Admission
	if d := DirectPlan("push", push); d.Wait != "2m" || d.Execution != "55s" || d.Total != "2m55s" {
		t.Fatal(d)
	}
	for _, tc := range []struct{ w, e, total string }{
		{"5m", "6m", "10m0s"}, {"2000000h", "2000000h", "10m0s"}, {"0s", "1m", ""}, {"2m", "bad", ""},
	} {
		if got := directTotal(tc.w, tc.e); got != tc.total {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}

func TestDirectWaitPressureExpiry(t *testing.T) {
	for _, profile := range []string{"commit", "dev", "push"} {
		t.Run(profile, func(t *testing.T) { checkPressureExpiry(t, profile) })
	}
}

func checkPressureExpiry(t *testing.T, profile string) {
	t.Helper()
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	pressureProbe = func(context.Context) (string, bool) { return "low disk", false }
	opts := f.options("true")
	opts.ProfileName = profile
	opts.Profile.Admission.WaitTimeout = "200ms"
	head := headOf(t, f.root)
	r, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
	if !errors.Is(err, ErrDirectWait) || r.Status != "timed_out" || r.Admission == nil || r.Admission.Outcome != "wait_timeout" || f.executions(t) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	receipts, readErr := Status(f.state)
	if readErr != nil || len(receipts) != 1 || receipts[0].ID != r.ID {
		t.Fatalf("read admission receipt: %+v %v", receipts, readErr)
	}
	for _, report := range []Report{r, receipts[0]} {
		if report.RequestedHead != head || report.Attestation.Available || report.Attestation.Commit != "" {
			t.Fatalf("expected requested HEAD %s without execution evidence: %+v", head, report)
		}
	}
	var signal strings.Builder
	ReportCheckFailure(&signal, r, err)
	if profile != "dev" {
		if signal.Len() != 0 {
			t.Fatalf("%s signaled %q", profile, signal.String())
		}
		return
	}
	if signal.String() != "dev-admission-timeout-v1\n" {
		t.Fatalf("device wait signal %q", signal.String())
	}
	for _, mixed := range []error{errors.Join(err, context.Canceled), errors.Join(err, errors.New("cleanup")), errDirectTotal} {
		signal.Reset()
		ReportCheckFailure(&signal, r, mixed)
		if signal.Len() != 0 {
			t.Fatalf("unexpected signal for %v: %q", mixed, signal.String())
		}
	}
}

func TestDirectWaitAfterBusyDoesNotProveAdmissionExpiry(t *testing.T) {
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	owner := strings.Repeat("a", 32)
	held, err := acquire(f.state, f.root, owner)
	if err != nil {
		t.Fatal(err)
	}
	defer held.release()
	// Move the first lease's lock after admission. Release then reports an
	// error alongside the busy root. The next attempt waits for pressure.
	var probes atomic.Int32
	var moved bool
	pressureProbe = func(context.Context) (string, bool) {
		switch probes.Add(1) {
		case 1:
			return "", false
		case 2:
			locks, err := filepath.Glob(filepath.Join(f.resource, "*.lock"))
			if err != nil {
				t.Error(err)
			}
			for _, path := range locks {
				if safeID(strings.TrimSuffix(filepath.Base(path), ".lock")) {
					if err := os.Rename(path, path+".moved"); err != nil {
						t.Error(err)
					} else {
						moved = true
					}
				}
			}
			return "", false
		}
		return "low disk", false
	}
	opts := f.options("true")
	opts.ProfileName = "dev"
	opts.Profile.Admission.WaitTimeout = "2s"
	r, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
	if !moved || !errors.Is(err, ErrDirectWait) || r.Status != "timed_out" || r.ID == owner || probes.Load() < 3 || f.executions(t) != 0 {
		t.Fatalf("unexpected retry result: %+v %v", r, err)
	}
	var signal strings.Builder
	ReportCheckFailure(&signal, r, err)
	if signal.Len() != 0 {
		t.Fatalf("retry signaled %q", signal.String())
	}
}

func TestDirectExecutionSurvivesWaitDeadline(t *testing.T) {
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	opts := f.options("sleep 0.8")
	opts.ProfileName = "dev"
	opts.Profile.Admission.WaitTimeout = "1s"
	r, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
	if err != nil || r.Status != "succeeded" || f.executions(t) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestDirectExecutionTimeoutSignal(t *testing.T) {
	const signal = "dev-execution-timeout-v1\n"
	for _, tc := range []struct {
		name, command, want string
	}{
		{"profile", "exec sleep 30", signal},
		{"node observation", "exec sleep 30", signal},
		{"leader already terminated", "sleep 5 & sleep 0.4; kill -TERM $$", ""},
		{"step", "exec sleep 30", ""},
		{"changed input", "echo changed > input; exec sleep 30", ""},
		{"mixed step failure", "exec sleep 30", ""},
		{"uncertain cleanup", "exec sleep 30", ""},
		{"other profile", "exec sleep 30", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			opts := f.options(tc.command)
			opts.ProfileName = "dev"
			opts.Profile.Timeout = "1s"
			opts.Profile.Steps[0].Run = tc.command
			ctx := t.Context()
			switch tc.name {
			case "node observation":
				opts.Profile.Steps[0].Environment = map[string]string{"DVA_NODE_RUNNER": "node"}
			case "step":
				opts.Profile.Timeout = "10s"
				opts.Profile.Steps[0].Timeout = "1s"
			case "mixed step failure":
				failFast := false
				opts.Profile.FailFast = &failFast
				opts.Profile.MaxParallel = 2
				opts.Profile.Steps = append(opts.Profile.Steps, config.CIStep{Name: "failure", Run: "exit 1"})
			case "uncertain cleanup":
				ctx = context.WithValue(ctx, resourceCleanupProbeKey{}, func(int) bool { return false })
			case "other profile":
				opts.ProfileName = "commit"
			}
			r, err := RunDirect(ctx, opts, f.request(f.root, time.Second).Key)
			var out strings.Builder
			ReportCheckFailure(&out, r, err)
			if !errors.Is(err, context.DeadlineExceeded) || out.String() != tc.want {
				t.Fatalf("signal %q, status %s, admission %+v, error %v", out.String(), r.Status, r.Admission, err)
			}
			if tc.want == "" {
				return
			}
			if r.Status != "timed_out" || r.Admission.Outcome != "completed" ||
				r.Attestation.Before == "" || r.Attestation.Before != r.Attestation.After {
				t.Fatalf("incomplete timeout evidence: %+v", r)
			}
			receipts, readErr := Status(f.state)
			if readErr != nil || len(receipts) != 1 || receipts[0].ID != r.ID || receipts[0].Status != "timed_out" {
				t.Fatalf("missing terminal receipt: %+v %v", receipts, readErr)
			}
			out.Reset()
			for _, mixed := range []error{errors.New(err.Error()), errors.Join(err, context.Canceled), errors.Join(err, errors.New("cleanup"))} {
				ReportCheckFailure(&out, r, mixed)
			}
			r.Queue.Role = "joined"
			ReportCheckFailure(&out, r, err)
			if out.Len() != 0 {
				t.Fatalf("reconstructed, mixed or joined evidence: %q", out.String())
			}
		})
	}
}

func TestDirectWaitHonorsEarlierParent(t *testing.T) {
	parent, cancel := context.WithTimeoutCause(t.Context(), time.Millisecond, errDirectTotal)
	defer cancel()
	var w directWait
	w.start(parent, time.Minute, Options{})
	defer w.stop()
	<-w.ctx.Done()
	if context.Cause(w.ctx) != errDirectTotal {
		t.Fatal(context.Cause(w.ctx))
	}
}

// Deliberately withhold Wait until the leader has exited. A successful
// signal syscall alone cannot distinguish this state from live work.
func TestLeaderBeforeReap(t *testing.T) {
	if !liveLeader(os.Getpid()) {
		t.Fatal("cannot observe live process")
	}
	cmd := exec.Command("/bin/sh", "-c", "kill -TERM $$")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Wait() }()
	deadline := time.Now().Add(2 * time.Second)
	for liveLeader(cmd.Process.Pid) && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if liveLeader(cmd.Process.Pid) {
		t.Fatal("exited leader counted as live before Wait")
	}
}
