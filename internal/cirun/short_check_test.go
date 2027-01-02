//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func shortProfile() config.CIProfile {
	return config.CIProfile{Timeout: "10s", Admission: &config.CIAdmission{Class: "light", Priority: "interactive", WaitTimeout: "10s"}}
}

func TestShortCheckPlan(t *testing.T) {
	if !pressureSupported() {
		t.Skip("requires managed host")
	}
	t.Setenv("DVA_RESOURCE_POLICY", "policy")
	p := shortProfile()
	plan := DirectPlan("quick", p)
	if plan.Lane != shortLane || plan.Wait != shortLaneWait || plan.Execution != "10s" || plan.Total != "15s" || plan.Admission.WaitTimeout != plan.Wait {
		t.Fatalf("short plan: %+v %+v", plan, plan.Admission)
	}
	if p.Admission.WaitTimeout != "10s" {
		t.Fatalf("plan changed the declaration: %+v", p.Admission)
	}
	// commit already counts its wait separately and keeps the declared one.
	if plan := DirectPlan("commit", p); plan.Lane != shortLane || plan.Wait != "10s" || plan.Total != "20s" {
		t.Fatalf("commit plan: %+v", plan)
	}
	for name, change := range map[string]func(*config.CIProfile){
		"heavy":           func(p *config.CIProfile) { p.Admission.Class = "heavy" },
		"normal priority": func(p *config.CIProfile) { p.Admission.Priority = "normal" },
		"longer limit":    func(p *config.CIProfile) { p.Timeout = "11s" },
		"no limit":        func(p *config.CIProfile) { p.Timeout = "" },
		"release purpose": func(p *config.CIProfile) { p.Purpose = "release" },
		"undeclared":      func(p *config.CIProfile) { p.Admission = nil },
	} {
		t.Run(name, func(t *testing.T) {
			p := shortProfile()
			change(&p)
			if plan := DirectPlan("quick", p); plan.Lane != "" || plan.Wait != "" {
				t.Fatalf("unexpected short plan: %+v", plan)
			}
		})
	}
}

func shortOptions(f queueFixture, name string) Options {
	opts := f.options(`test "$DVA_RESOURCE_WORKER_LIMIT" = 1`)
	opts.ProfileName = name
	opts.Profile.Admission.Class, opts.Profile.Admission.Priority = "light", "interactive"
	return opts
}

func fixShortSlots(t *testing.T, slots int) {
	t.Helper()
	old := hostShortSlots
	hostShortSlots = func() int { return slots }
	t.Cleanup(func() { hostShortSlots = old })
}

// The incident this lane prevents: heavy work held the host during a memory
// warning, and a check of about one second spent its whole limit waiting.
func TestShortCheckStartsBesideHeavyWork(t *testing.T) {
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	p, digest, err := resourceadmission.ReadPolicy(f.policy)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	lease, err := resourceadmission.Acquire(ctx, f.resource, p, digest, "heavy", "background")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.Complete(ctx); err != nil {
			t.Error(err)
		}
	}()
	pressureProbe = func(context.Context) (string, bool) { return memoryWarning, false }
	r, err := RunDirect(ctx, shortOptions(f, "quick"), f.request(f.root, time.Second).Key)
	if err != nil || r.Status != "succeeded" || f.executions(t) != 1 {
		t.Fatalf("short check: %+v %v", r, err)
	}
	if r.Admission == nil || r.Admission.Outcome != "completed" || r.Admission.ClaimID != "" {
		t.Fatalf("short check took an ordinary claim: %+v", r.Admission)
	}
}

func TestShortCheckWaitsForPlace(t *testing.T) {
	f := newQueueFixture(t)
	// The host is idle and ordinary light work may use two workers, so the one
	// worker the script expects can come only from the lane.
	policy := `{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m","worker_limits":{"heavy":4,"light":2}}`
	if err := os.WriteFile(f.policy, []byte(policy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	fixShortSlots(t, 1)
	slot, err := resourceadmission.AcquireShort(t.Context(), f.resource, 1)
	if err != nil {
		t.Fatal(err)
	}
	opts := shortOptions(f, "commit")
	opts.Profile.Admission.WaitTimeout = "2s" // also covers locks and git setup
	r, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
	if !errors.Is(err, ErrDirectWait) || f.executions(t) != 0 {
		t.Fatalf("ran without a place: %+v %v", r, err)
	}
	if r.Admission == nil || r.Admission.Outcome != "wait_timeout" || r.Admission.WaitReason != "short check slots" {
		t.Fatalf("missing wait reason: %+v", r.Admission)
	}
	if err := slot.Release(); err != nil {
		t.Fatal(err)
	}
	// The finished run must give its own place back, so run twice.
	for want := 1; want <= 2; want++ {
		opts := shortOptions(f, "commit")
		opts.Fresh = true
		if r, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key); err != nil || f.executions(t) != want {
			t.Fatalf("run %d: %+v %v", want, r, err)
		}
	}
}

func TestShortCheckStillHeldByHostShortage(t *testing.T) {
	for name, probe := range map[string]func(context.Context) (string, bool){
		"critical memory": func(context.Context) (string, bool) { return memoryWarning, true },
		"other shortage":  func(context.Context) (string, bool) { return "disk space", false },
	} {
		t.Run(name, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			pressureProbe = probe
			opts := shortOptions(f, "commit")
			opts.Profile.Admission.WaitTimeout = "1s" // also covers locks and git setup
			r, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
			if !errors.Is(err, ErrDirectWait) || f.executions(t) != 0 {
				t.Fatalf("ran during a shortage: %+v %v", r, err)
			}
			if r.Admission == nil || r.Admission.DeviceWaitDuration == nil {
				t.Fatalf("stopped before the host check: %+v", r.Admission)
			}
		})
	}
}
