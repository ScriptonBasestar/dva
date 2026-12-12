//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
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
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	pressureProbe = func(context.Context) (string, bool) { return "low disk", false }
	opts := f.options("true")
	opts.ProfileName = "commit"
	opts.Profile.Admission.WaitTimeout = "200ms"
	r, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
	if !errors.Is(err, ErrDirectWait) || r.Status != "timed_out" || r.Admission == nil || r.Admission.Outcome != "wait_timeout" || f.executions(t) != 0 {
		t.Fatalf("%+v %v", r, err)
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
