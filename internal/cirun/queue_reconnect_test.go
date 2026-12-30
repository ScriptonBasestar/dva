//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestReconnectInheritedCancellation(t *testing.T) {
	t.Parallel()
	f := coverageFixture(t)
	ctx := t.Context()
	first := coverageRequired(f.dev, f.commit(t, f.dev, "original"))
	first.Profile = "narrow"
	f.integrate(t, first.Head)
	old := f.recorded(t, first)
	second := coverageRequired(f.dev, f.commit(t, f.dev, "integrated"))
	f.integrate(t, second.Head)
	middle := f.recorded(t, second)
	f.wantReplaced(t, old.ID, middle.ID)
	cancelled, err := f.store.Cancel(middle.ID, "consolidate")
	if err != nil {
		t.Fatal(err)
	}
	unrelated := cancelled
	unrelated.CoverageBaseBound = false
	if unrelated.HasSuccessorLookup() {
		t.Fatal("direct cancellation exposed as inherited")
	}
	check := func(state, id string) {
		t.Helper()
		got := f.store.ResolveSuccessor(ctx, old.ID)
		if got == nil || got.EffectiveResult != state || got.Satisfied != (state == RequestPass) || got.ResolvedRequestID != id {
			t.Fatalf("want %s %s, got %+v", state, id, got)
		}
		if id != "" && (got.ReconnectedFrom != middle.ID || !slices.Equal(got.Chain, []string{old.ID, middle.ID, id})) {
			t.Fatalf("wrong chain %+v", got)
		}
	}
	check("unresolved", "")
	user := IntakeRequest{Dir: f.dev, Head: f.commit(t, f.dev, "new"), Profile: "full", QueueIntent: QueueIntent{QueuePurpose: "user"}}
	next := f.recorded(t, user)
	check("unresolved", "")
	f.integrate(t, next.Head)
	check(RequestPending, next.ID)
	if got := f.store.ResolveSuccessor(ctx, middle.ID); got == nil || got.ResolvedRequestID != next.ID || got.Satisfied {
		t.Fatalf("middle key: %+v", got)
	}
	save := func(r QueueRequestRecord) {
		t.Helper()
		if err := f.store.writeRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	wrong := next
	wrong.Base = first.Head
	save(wrong)
	check("unresolved", "")
	next.State = RequestRunning
	save(next)
	check(RequestRunning, next.ID)
	_, proof, ok := evidenceProfile(next, queuedConfig(ctx, next))
	if !ok {
		t.Fatal("profile unavailable")
	}
	next.State, next.Attempts = RequestPass, 1
	replayReceipt(t, f, &next, "succeeded", proof.Profile, "a")
	check("unresolved", "")
	body, err := os.ReadFile(next.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	write := func() {
		t.Helper()
		data, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(next.Receipt, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	report.Steps = []StepReport{{Name: "unit", Status: "succeeded"}, {Name: "extra", Status: "succeeded"}}
	report.Provenance.ProfileSHA256 = strings.Repeat("0", 64)
	write()
	check("unresolved", "")
	report.Provenance.ProfileSHA256 = proof.Profile
	report.Request.ID = old.ID
	write()
	check("unresolved", "")
	report.Request.ID = next.ID
	write()
	check(RequestPass, next.ID)
	if _, err := f.store.Result(old.ID); err == nil {
		t.Fatal("invented direct receipt")
	}
	user.Head = f.commit(t, f.dev, "newest")
	f.integrate(t, user.Head)
	latest := f.recorded(t, user)
	check(RequestPending, latest.ID)
	// An inconclusive latest execution must not revive the older pass.
	for _, state := range []string{RequestUnknown, RequestSkipped} {
		latest.State, latest.Attempts = state, 1
		save(latest)
		check("unresolved", "")
	}
	latest.State, latest.Attempts = RequestFail, 1
	replayReceipt(t, f, &latest, "failed", proof.Profile, "b")
	check(RequestFail, latest.ID)
	if got := f.record(t, middle.ID); got.Reason != "cancelled_by_owner" || got.SupersededBy != "" {
		t.Fatal("rewrote cancellation")
	}
}
