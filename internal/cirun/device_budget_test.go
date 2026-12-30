//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"os"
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
	for _, tc := range []struct{ w, e, total string }{
		{"5m", "6m", "10m0s"}, {"2000000h", "2000000h", "10m0s"}, {"0s", "1m", ""}, {"2m", "bad", ""},
	} {
		if got := directTotal(tc.w, tc.e); got != tc.total {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}

func TestDirectWaitPressureExpiry(t *testing.T) {
	for _, profile := range []string{"commit", "dev"} {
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
	if profile == "commit" {
		if signal.Len() != 0 {
			t.Fatalf("commit signaled %q", signal.String())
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
