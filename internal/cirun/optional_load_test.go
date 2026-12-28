//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"testing"
)

func TestOptionalLoadPolicy(t *testing.T) {
	t.Setenv(ScheduleEnv, writeSchedule(t, adrSchedule))
	t.Setenv(optionalLoadPolicy, "skip")
	in := IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	rec := QueueRequestRecord{QueueIntent: in.QueueIntent, Estimate: RequestEstimate{Class: "heavy", Timeout: "1m", WaitTimeout: "10s"}}
	now := kst(t, "17:00")
	busy := func() HostSample { return HostSample{CPUs: 4, Load5: 1} }
	got := optionalLoadDecision(in, rec, now, busy)
	if got == nil || got.State != RequestSkipped || got.Reason != "optional_cpu_load" || got.ExitCode != 1 || got.Record != nil {
		t.Fatalf("busy = %+v", got)
	}
	for _, at := range []string{"04:00", "10:00"} {
		if got := optionalLoadDecision(in, rec, kst(t, at), busy); got != nil {
			t.Fatalf("non-load window %s = %+v", at, got)
		}
	}
	for _, host := range []HostSample{{CPUs: 4, Load5: 0.9}, {Err: errors.New("unavailable")}, {CPUs: 4, SwapUsed: 1 << 34}} {
		if got := optionalLoadDecision(in, rec, now, func() HostSample { return host }); got != nil {
			t.Fatalf("other gate = %+v", got)
		}
	}
	noProbe := func() HostSample { t.Fatal("unexpected load probe"); return HostSample{} }
	for _, change := range []func(*IntakeRequest, *QueueRequestRecord){
		func(i *IntakeRequest, _ *QueueRequestRecord) { i.QueuePurpose = "" },
		func(i *IntakeRequest, _ *QueueRequestRecord) { i.QueuePurpose = "required" },
		func(i *IntakeRequest, _ *QueueRequestRecord) { i.QueuePurpose = "user" },
		func(i *IntakeRequest, _ *QueueRequestRecord) { i.Rerun = true },
		func(i *IntakeRequest, _ *QueueRequestRecord) { i.Executor = "builder" },
		func(i *IntakeRequest, _ *QueueRequestRecord) { i.IntakePath = IntakePathWaitHandoff },
		func(_ *IntakeRequest, r *QueueRequestRecord) { r.FederationScope = "shared" },
		func(_ *IntakeRequest, r *QueueRequestRecord) { r.Estimate.Class = "light" },
	} {
		i, r := in, rec
		change(&i, &r)
		if got := optionalLoadDecision(i, r, now, noProbe); got != nil {
			t.Fatalf("ineligible = %+v", got)
		}
	}
	t.Setenv(optionalLoadPolicy, "")
	if got := optionalLoadDecision(in, rec, now, noProbe); got != nil {
		t.Fatalf("default = %+v", got)
	}
}

func TestOptionalDecisionOnlyAffectsCreation(t *testing.T) {
	f := newIntakeFixture(t, nil)
	in := IntakeRequest{CheckDirty: true, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	t.Setenv(optionalLoadPolicy, "unknown")
	wantRefusal(t, f.submit(t, in), ReasonInvalidRequest)
	if records, err := f.store.List(true); err != nil || len(records) != 0 {
		t.Fatalf("unexpected records: %v, %v", records, err)
	}
	t.Setenv(optionalLoadPolicy, "queue")
	first := f.submit(t, in)
	if first.Intake != IntakeRecorded {
		t.Fatalf("first = %+v", first)
	}
	t.Setenv(optionalLoadPolicy, "skip")
	t.Setenv(ScheduleEnv, "")
	if live := f.submit(t, in); live.Intake != IntakeLive || live.Record.ID != first.Record.ID {
		t.Fatalf("live = %+v", live)
	}
	finishRequest(t, f.store, first.Record.ID, RequestFail)
	if done := f.submit(t, in); done.Intake != IntakeFinished || done.State != RequestFail || done.ExitCode != 1 {
		t.Fatalf("failure hidden: %+v", done)
	}
}

func TestPurposeLoadProtection(t *testing.T) {
	t.Setenv(ScheduleEnv, writeSchedule(t, adrSchedule))
	t.Setenv(optionalLoadPolicy, "skip")
	t.Setenv(priorityPolicyEnv, "purpose")
	in := IntakeRequest{QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	rec := QueueRequestRecord{QueueIntent: in.QueueIntent, Estimate: RequestEstimate{Class: "heavy", Timeout: "1m", WaitTimeout: "10s"}}
	for _, priority := range []string{"low", "normal", "high", "urgent"} {
		rec.QueuePriority = priority
		got := optionalLoadDecision(in, rec, kst(t, "17:00"), func() HostSample { return HostSample{CPUs: 4, Load5: 2} })
		if priority == "high" || priority == "urgent" {
			if got != nil {
				t.Fatalf("%s was dropped: %+v", priority, got)
			}
		} else if got == nil || got.State != RequestSkipped || got.ExitCode != 1 {
			t.Fatalf("%s was not skipped: %+v", priority, got)
		}
	}
}
