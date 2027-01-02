//go:build darwin || linux

package cirun

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func cumulativeFixture(t *testing.T) targetFixture {
	t.Helper()
	f := newTargetFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, path, strings.Replace(string(data), "queue_policy: latest-pending", "queue_required_policy: cumulative", 1))
	return f
}

func TestCumulativeIntegratedRange(t *testing.T) {
	f := cumulativeFixture(t)
	a := f.commit(t, f.dev, "a")
	submit := func(base, head string) QueueRequestRecord {
		f.integrate(t, head)
		return f.recorded(t, IntakeRequest{Dir: f.dev, Head: head, Base: base, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	}
	b := f.commit(t, f.dev, "b")
	first := submit(a, b)
	topic := f.worktree(t, "topic", b)
	c := f.commit(t, topic, "c")
	f.integrate(t, c)
	second := f.recorded(t, IntakeRequest{Dir: topic, Head: c, Base: b, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	f.git(t, f.dev, "merge", "--ff-only", c)
	f.wantReplaced(t, first.ID, second.ID)
	d := f.commit(t, f.dev, "d")
	third := submit(c, d)
	f.wantReplaced(t, second.ID, third.ID)
	if second.Base != a || third.Base != a || third.Head != d {
		t.Fatalf("wrong accumulated range: %s..%s", third.Base, third.Head)
	}
	exact := IntakeRequest{Dir: f.dev, Profile: "full", Head: d, Base: a, Policy: "all", QueueIntent: QueueIntent{QueuePurpose: "required"}}
	expected, refused, err := prepareQueueRequest(t.Context(), exact, nil)
	if err != nil || refused != nil || expected.Key != third.Key {
		t.Fatalf("unexpected key %s vs %s: %v %v", third.Key, expected.Key, refused, err)
	}
	exact.Base = c
	pin := f.recorded(t, exact)
	if pin.Base != c || pin.QueuePolicy != "all" || pin.Key == third.Key {
		t.Fatal("exact request changed")
	}
	e := f.commit(t, f.dev, "not landed")
	exact.Head, exact.Base, exact.Policy = e, d, ""
	if pending := f.recorded(t, exact); pending.Base != d || pending.QueuePolicy != "all" {
		t.Fatal("pre-landing range changed")
	}
}

func cumulativeTimeout(t *testing.T, f targetFixture, in IntakeRequest) QueueRequestRecord {
	t.Helper()
	old := f.recorded(t, in)
	return requeueTimeout(t, f, old, 2, "a")
}

func requeueTimeout(t *testing.T, f targetFixture, old QueueRequestRecord, limit int, letter string) QueueRequestRecord {
	t.Helper()
	claimed := old.RequestedAt.Add(time.Nanosecond)
	if _, err := f.store.markRunning(old.ID, "lease", drainNote{}, claimed); err != nil {
		t.Fatal(err)
	}
	old, err := f.store.recordResult(old.ID, drainResult{State: RequestUnknown, Reason: "timed_out", Counted: true}, limit, claimed.Add(time.Nanosecond))
	if err != nil || old.State != RequestPending {
		t.Fatalf("timeout did not requeue: %+v %v", old, err)
	}
	replayReceipt(t, f, &old, "timed_out", old.RequiredProfile, letter)
	writeTimeoutSteps(t, old, StepReport{Name: "unit", Status: "timed_out"})
	return f.record(t, old.ID)
}

func writeTimeoutSteps(t *testing.T, old QueueRequestRecord, steps ...StepReport) {
	t.Helper()
	dir := filepath.Dir(old.Receipt)
	report, err := readResultReceipt(dir, old.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	report.Steps = steps
	if err := writeReport(dir, report); err != nil {
		t.Fatal(err)
	}
}

func TestCumulativeTimeoutMixedReceipt(t *testing.T) {
	f := cumulativeFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	spec := strings.Replace(string(data), "    full:\n", "    full:\n      fail_fast: false\n", 1)
	writeTreeFile(t, path, strings.Replace(spec, "    plain:\n", "        - name: extra\n          run: 'true'\n    plain:\n", 1))
	a := f.commit(t, f.dev, "a")
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	in := IntakeRequest{Dir: f.dev, Profile: "full", Head: b, Base: a, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	old := cumulativeTimeout(t, f, in)
	c := f.commit(t, f.dev, "c")
	f.integrate(t, c)
	in.Base, in.Head = b, c
	deadline := StepReport{Name: "extra", Status: "timed_out"}
	for _, status := range []string{"failed", "running", "canceled", "unknown"} {
		writeTimeoutSteps(t, old, StepReport{Name: "unit", Status: status}, deadline)
		planned, refusal, err := f.store.prepareCumulative(t.Context(), in)
		if err != nil || refusal != nil || planned.Base != b {
			t.Fatalf("mixed %s receipt widened the range: %+v %v %v", status, planned, refusal, err)
		}
	}
	writeTimeoutSteps(t, old, StepReport{Name: "unit", Status: "succeeded"}, deadline)
	next := f.recorded(t, in)
	f.wantReplaced(t, old.ID, next.ID)
	writeTimeoutSteps(t, old, StepReport{Name: "unit", Status: "failed"}, deadline)
	if got := f.store.ResolveSuccessor(t.Context(), old.ID); got == nil || got.EffectiveResult != "unresolved" || got.Satisfied {
		t.Fatalf("mixed receipt accepted at lookup: %+v", got)
	}
}

func TestCumulativeTimeoutInheritedAcrossProfiles(t *testing.T) {
	f := coverageFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, path, strings.Replace(string(data), "    narrow:\n", "    narrow:\n      queue_required_policy: cumulative\n", 1))
	a := f.commit(t, f.dev, "a")
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	in := IntakeRequest{Dir: f.dev, Profile: "narrow", Head: b, Base: a, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	old := cumulativeTimeout(t, f, in)
	c := f.commit(t, f.dev, "c")
	f.integrate(t, c)
	in.Base, in.Head = b, c
	next := f.recorded(t, in)
	f.wantReplaced(t, old.ID, next.ID)
	next = requeueTimeout(t, f, next, 3, "b")
	in.Profile, in.Base = "full", a
	broad := f.recorded(t, in)
	f.wantReplaced(t, next.ID, broad.ID)
	if broad.InheritedAttempts != 2 || broad.Attempts != 0 {
		t.Fatalf("cross-profile budget reset: %+v", broad)
	}
	applyResult(&broad, drainResult{State: RequestUnknown, Reason: "timed_out", Counted: true}, 3, time.Now())
	if broad.State != RequestUnknown {
		t.Fatal("fourth attempt permitted")
	}
}

func TestCumulativeTimeoutQueuePrepare(t *testing.T) {
	f := cumulativeFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, path, strings.Replace(string(data), "    full:\n", "    full:\n      queue_prepare: 'true'\n", 1))
	a := f.commit(t, f.dev, "a")
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	in := IntakeRequest{Dir: f.dev, Profile: "full", Head: b, Base: a, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	old := cumulativeTimeout(t, f, in)
	writeTimeoutSteps(t, old, StepReport{Name: "queue-prepare", Status: "succeeded"}, StepReport{Name: "unit", Status: "timed_out"})
	c := f.commit(t, f.dev, "c")
	f.integrate(t, c)
	in.Base, in.Head = b, c
	next := f.recorded(t, in)
	if next.Base != b || f.record(t, old.ID).State != RequestPending {
		t.Fatal("queue_prepare retry was merged")
	}
}

func TestCumulativeTimeoutSuccessor(t *testing.T) {
	f := cumulativeFixture(t)
	a := f.commit(t, f.dev, "a")
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	in := IntakeRequest{Dir: f.dev, Profile: "full", Head: b, Base: a, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	old := cumulativeTimeout(t, f, in)
	if old.ReplacementRetentionReason() != "execution_or_hold_history" {
		t.Fatal("timeout lost ordinary history protection")
	}
	c := f.commit(t, f.dev, "c")
	f.integrate(t, c)
	in.Base, in.Head = b, c
	next := f.recorded(t, in)
	f.wantReplaced(t, old.ID, next.ID)
	prior := f.record(t, old.ID)
	if prior.Receipt != old.Receipt || prior.Attempts != 1 || prior.RetryReason != "timed_out" ||
		!prior.RetryQueuedAt.Equal(old.RetryQueuedAt) || !reflect.DeepEqual(prior.DrainAttempts, old.DrainAttempts) ||
		!reflect.DeepEqual(prior.Submissions, old.Submissions) || prior.CancelSession != old.CancelSession {
		t.Fatalf("timeout history changed: %+v", prior)
	}
	if next.Base != a || next.Head != c || next.Attempts != 0 || next.InheritedAttempts != 1 || next.Receipt != "" ||
		next.Submissions[0].RequestedBase != b || next.Submissions[0].RequestedHead != c {
		t.Fatalf("wrong successor: %+v", next)
	}
	d := f.commit(t, f.dev, "d")
	f.integrate(t, d)
	in.Base, in.Head = c, d
	last := f.recorded(t, in)
	if last.Base != a || last.InheritedAttempts != 1 {
		t.Fatalf("lost inherited budget: %+v", last)
	}
	got := f.store.ResolveSuccessor(t.Context(), old.ID)
	if got == nil || got.ResolvedRequestID != last.ID || got.EffectiveResult != RequestPending || got.Satisfied || got.Evidence != nil {
		t.Fatalf("pending successor credited a result: %+v", got)
	}
	if _, err := f.store.Result(old.ID); err == nil {
		t.Fatal("timeout became a direct result")
	}
	if _, err := f.store.markRunning(last.ID, "lease", drainNote{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	last, err := f.store.recordResult(last.ID, drainResult{State: RequestUnknown, Reason: "timed_out", Counted: true}, 2, time.Now())
	if err != nil || last.State != RequestUnknown || last.Attempts != 1 || !last.RetryQueuedAt.IsZero() {
		t.Fatalf("retry budget reset: %+v %v", last, err)
	}
	if got := f.store.ResolveSuccessor(t.Context(), old.ID); got == nil || got.Satisfied || got.EffectiveResult != "unresolved" {
		t.Fatalf("timeout credited a result: %+v", got)
	}
}

func TestCumulativeTimeoutProtection(t *testing.T) {
	f := cumulativeFixture(t)
	a := f.commit(t, f.dev, "a")
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	in := IntakeRequest{Dir: f.dev, Head: b, Base: a, Profile: "full", QueueIntent: QueueIntent{QueuePurpose: "required"}}
	old := cumulativeTimeout(t, f, in)
	for _, tc := range []struct {
		name   string
		change func(*QueueRequestRecord)
	}{
		{"joined", func(r *QueueRequestRecord) { r.LiveJoins = new(uint64); *r.LiveJoins = 1 }},
		{"unknown joins", func(r *QueueRequestRecord) { r.LiveJoins = nil }},
		{"active lease", func(r *QueueRequestRecord) { r.LeaseClaim = "lease" }},
		{"multiple attempts", func(r *QueueRequestRecord) { r.Attempts++ }},
		{"manual hold", func(r *QueueRequestRecord) {
			r.DrainAttempts = append(r.DrainAttempts, DrainAttempt{Reason: "manual_hold"})
		}},
		{"user", func(r *QueueRequestRecord) { r.QueuePurpose = "user" }},
		{"pin", func(r *QueueRequestRecord) { r.QueuePolicy = "all" }},
		{"wrong cause", func(r *QueueRequestRecord) { r.RetryReason = "canceled" }},
		{"missing receipt", func(r *QueueRequestRecord) { r.Receipt = "" }},
		{"wrong profile", func(r *QueueRequestRecord) { r.RequiredProfile = strings.Repeat("f", 64) }},
		{"missing claim", func(r *QueueRequestRecord) { r.DrainAttempts = r.DrainAttempts[1:] }},
		{"operator override", func(r *QueueRequestRecord) { r.PrioritySource = "request" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := old
			tc.change(&r)
			if f.store.cumulativePending(r) {
				t.Fatal("protected request became replaceable")
			}
		})
	}
	c := f.commit(t, f.dev, "c")
	f.integrate(t, c)
	in.Head, in.Base = c, b
	planned, refusal, err := f.store.prepareCumulative(t.Context(), in)
	if err != nil || refusal != nil || planned.Base != a {
		t.Fatalf("range was not planned: %+v %v %v", planned, refusal, err)
	}
	if _, err := f.store.markRunning(old.ID, "lease", drainNote{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.submit(planned, false); !errors.Is(err, errCumulativeChanged) {
		t.Fatalf("stale plan accepted after claim: %v", err)
	}
	if f.record(t, old.ID).State != RequestRunning {
		t.Fatal("running request replaced")
	}
}

func TestCumulativeTimeoutSameHead(t *testing.T) {
	f := cumulativeFixture(t)
	a := f.commit(t, f.dev, "a")
	b := f.commit(t, f.dev, "b")
	c := f.commit(t, f.dev, "c")
	f.integrate(t, c)
	in := IntakeRequest{Dir: f.dev, Profile: "full", Head: c, Base: b, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	old := cumulativeTimeout(t, f, in)
	if repeat := f.submit(t, in); repeat.Record == nil || repeat.Record.ID != old.ID || repeat.Record.Attempts != 1 {
		t.Fatalf("same key reset the attempt: %+v", repeat)
	}
	in.Base = a
	next := f.recorded(t, in)
	f.wantReplaced(t, old.ID, next.ID)
	if next.Base != a || next.Head != c || next.InheritedAttempts != 1 {
		t.Fatalf("wrong wider range: %+v", next)
	}
	if got := f.store.ResolveSuccessor(t.Context(), old.ID); got == nil || got.EffectiveResult != RequestPending || got.Satisfied {
		t.Fatalf("missing pending link: %+v", got)
	}
	if err := os.Remove(old.Receipt); err != nil {
		t.Fatal(err)
	}
	if got := f.store.ResolveSuccessor(t.Context(), old.ID); got == nil || got.EffectiveResult != "unresolved" || got.Satisfied {
		t.Fatalf("accepted missing evidence: %+v", got)
	}
}

// Prepare on an empty snapshot, publish the later range, then attempt
// the stale write. This forces the race without a timing-dependent test.
func TestCumulativeOutOfOrder(t *testing.T) {
	for _, tc := range []struct {
		name, common string
		sameHead     bool
	}{{"reverse", "queue_policy: all", false}, {"same head", "queue_supersede_pending: false", true}, {"independent feedback", "queue_base_independent: true", true}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newTargetFixture(t)
			path := filepath.Join(f.dev, "dva.yml")
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			writeTreeFile(t, path, strings.Replace(string(data), "queue_policy: latest-pending", tc.common+"\n      queue_required_policy: cumulative", 1))
			a := f.commit(t, f.dev, "a")
			b := f.commit(t, f.dev, "b")
			c := f.commit(t, f.dev, "c")
			f.integrate(t, c)
			in := IntakeRequest{Dir: f.dev, Profile: "full", Head: b, Base: a, QueueIntent: QueueIntent{QueuePurpose: "required"}}
			if tc.sameHead {
				in.Head = c
			} else {
				in.Dir = f.worktree(t, "old-tip", b)
				in.Head, in.CheckDirty = "", true
			}
			stale, refusal, err := f.store.prepareCumulative(t.Context(), in)
			if err != nil || refusal != nil || stale.rangePlan == nil {
				t.Fatalf("unprepared range: %v %v", refusal, err)
			}
			narrow := in
			narrow.Dir, narrow.Head, narrow.Base, narrow.CheckDirty = f.dev, c, b, false
			broken := f
			broken.store = RequestStore{Dir: path} // a regular file
			if res := broken.submit(t, narrow); res.Reason != ReasonStoreError || res.State != RequestError || res.ExitCode != 5 || res.Record != nil {
				t.Fatalf("broken cumulative store: %+v", res)
			}
			old := f.recorded(t, narrow)
			if _, err := f.store.submit(stale, false); !errors.Is(err, errCumulativeChanged) {
				t.Fatalf("stale snapshot: %v", err)
			}
			next := f.recorded(t, in)
			if next.Head != c || next.Base != a || next.Key == old.Key {
				t.Fatalf("wrong range: %s..%s", next.Base, next.Head)
			}
			source := f.record(t, next.ID).Submissions[0]
			if source.RequestedBase != a || (tc.sameHead && source.RequestedHead != c) || (!tc.sameHead && source.RequestedHead != b) {
				t.Fatalf("lost original interval: %+v", source)
			}
			if !tc.sameHead {
				writeTreeFile(t, filepath.Join(in.Dir, "src/input"), "uncommitted")
				wantRefusal(t, f.submit(t, in), ReasonDirtyWorktree)
			}
			f.wantReplaced(t, old.ID, next.ID)
			got := f.store.ResolveSuccessor(t.Context(), old.ID)
			if got == nil || got.ResolvedRequestID != next.ID || got.EffectiveResult != RequestPending || got.Satisfied {
				t.Fatalf("missing range evidence: %+v", got)
			}
			for _, state := range []string{RequestPending, RequestRunning} {
				current := f.record(t, next.ID)
				current.State = state
				if err := f.store.writeRecord(current); err != nil {
					t.Fatal(err)
				}
				res := f.submit(t, narrow)
				if res.Intake != IntakeFinished || res.State != RequestCancelled || res.ExitCode != 1 || res.Record == nil || res.Record.ID != old.ID {
					t.Fatalf("repeat while successor %s: %+v", state, res)
				}
				if rows, err := f.store.List(false); err != nil || len(rows) != 1 || rows[0].ID != next.ID {
					t.Fatalf("unexpected live requests: %v %v", rows, err)
				}
			}
			narrow.Policy = "all"
			if pin := f.recorded(t, narrow); pin.Base != b || pin.QueuePolicy != "all" {
				t.Fatal("exact request was suppressed")
			}
		})
	}
}
