//go:build darwin || linux

package cirun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func requiredCandidate(dir, head string) IntakeRequest {
	return IntakeRequest{Dir: dir, Head: head, Policy: "latest-pending", QueueIntent: QueueIntent{QueuePurpose: "required"}}
}

// An accepted submission names the same differences as a refusal. The ignored
// .env holds secrets, so only locations may leave the comparison.
func TestRecordedRequestNamesDifferingEnvFiles(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	f.declareExample(t)
	writeTreeFile(t, filepath.Join(f.dev, ".env"), "TOKEN=private-before\n")
	first := f.submit(t, requiredCandidate(f.dev, f.commit(t, f.dev, "a")))
	if first.Intake != IntakeRecorded || len(first.EnvDifferences) != 0 {
		t.Fatalf("first = %+v", first)
	}
	writeTreeFile(t, filepath.Join(f.dev, ".env"), "TOKEN=private-after\n")
	writeTreeFile(t, filepath.Join(f.dev, ".env.example"), "DVA_TEST_PIN=private-pin\n")
	second := f.submit(t, requiredCandidate(f.dev, f.commit(t, f.dev, "b")))
	want := map[string][]string{first.Record.ID: {".env", ".env.example"}}
	if second.Intake != IntakeRecorded || !reflect.DeepEqual(second.EnvDifferences, want) {
		t.Fatalf("second = %+v, want recorded naming %v", second, want)
	}
	if got := f.record(t, first.Record.ID); got.State != RequestPending {
		t.Fatalf("first after second = %+v, want pending", got)
	}
	data, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-before", "private-after", "private-pin"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("result exposes %q: %s", secret, data)
		}
	}
}

func TestRequiredTransfer(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	first := f.recorded(t, requiredCandidate(f.dev, a))
	if !first.transferableRequired() || first.PendingTarget != developTracking {
		t.Fatalf("first: %+v", first)
	}
	if dupe := f.submit(t, requiredCandidate(f.dev, a)); dupe.Intake != IntakeLive || *dupe.Record.LiveJoins != 0 {
		t.Fatalf("duplicate %+v", dupe)
	}
	other := f.worktree(t, "topic", a)
	b := f.commit(t, other, "b")
	second := f.recorded(t, requiredCandidate(other, b))
	if f.record(t, first.ID).State != RequestPending {
		t.Fatal("unintegrated cross-branch transfer")
	}
	f.integrate(t, b)
	plan, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || plan.Replacements[first.ID] != second.ID {
		t.Fatalf("preview %+v %v", plan, err)
	}
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, first.ID, second.ID)
}

func TestRequiredRebaseProof(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	base := headOf(t, f.dev)
	other := f.worktree(t, "topic", base)
	a := f.commit(t, f.dev, "exact")
	writeTreeFile(t, filepath.Join(other, "unrelated"), "other")
	commitIntakeFixture(t, other, "advance")
	b := f.commit(t, other, "exact")
	prior := f.recorded(t, requiredCandidate(f.dev, a))
	next := prior
	next.Head = b
	if !replacementCovers(t.Context(), prior, next) {
		t.Fatal("identical replay onto newer base")
	}
	next.Head = f.commit(t, other, "exact ")
	if replacementCovers(t.Context(), prior, next) {
		t.Fatal("changed content covered")
	}
	next = prior
	next.RequiredProfile = strings.Repeat("0", 64)
	if prior.sameReplacementScope(next) {
		t.Fatal("profile change")
	}
	next = prior
	next.Base = base
	if prior.sameReplacementScope(next) {
		t.Fatal("base change")
	}
}

func TestRequiredPolicyAndExactJoin(t *testing.T) {
	t.Parallel()
	spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_required_policy: latest-pending\n", 1)
	f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
	in := requiredCandidate(f.root, headOf(t, f.root))
	in.Policy = ""
	first := f.submit(t, in)
	if first.Record == nil || !first.Record.transferableRequired() {
		t.Fatalf("configured: %+v", first)
	}
	in.Policy = "all"
	if res := f.submit(t, in); res.Intake != IntakeLive || res.Record.ReplacementRetentionReason() != "joined_request" {
		t.Fatalf("exact join: %+v", res)
	}
	writeTreeFile(t, filepath.Join(f.root, "change"), "second")
	commitIntakeFixture(t, f.root, "advance")
	in.Head = headOf(t, f.root)
	exact := f.submit(t, in)
	if exact.Record == nil || exact.Record.transferableRequired() || exact.Record.ReplacementRetentionReason() != "protected_purpose" {
		t.Fatalf("pinned %+v", exact)
	}
	in.Policy = "latest-only"
	wantRefusal(t, f.submit(t, in), ReasonInvalidRequest)
	in.QueuePurpose = "user"
	in.Policy = "latest-pending"
	wantRefusal(t, f.submit(t, in), ReasonInvalidRequest)
}

func TestRequiredOriginalID(t *testing.T) {
	t.Parallel()
	testOriginalID(t, "required")
}

func TestOptionalIntegrationOriginalID(t *testing.T) {
	t.Parallel()
	testOriginalID(t, "optional")
}

func testOriginalID(t *testing.T, purpose string) {
	t.Helper()
	f := newTargetFixture(t)
	if purpose == "optional" {
		spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      purpose: integration\n", 1)
		writeTreeFile(t, f.dev+"/dva.yml", spec)
		commitIntakeFixture(t, f.dev, "integration without a standard contract")
	}
	var first, last QueueRequestRecord
	for i, label := range []string{"first", "second", "third"} {
		h := f.commit(t, f.dev, label)
		f.integrate(t, h)
		last = f.recorded(t, IntakeRequest{Dir: f.dev, Head: h, QueueIntent: QueueIntent{QueuePurpose: purpose}})
		if i == 0 {
			first = last
		}
	}
	check := func(state string) {
		t.Helper()
		got := f.store.ResolveSuccessor(t.Context(), first.ID)
		if got == nil || len(got.Chain) != 3 || got.EffectiveResult != state || got.Satisfied != (state == RequestPass) || (state != "unresolved" && got.ResolvedHead != last.Head) {
			t.Fatalf("want %s: %+v", state, got)
		}
	}
	if last.canJoinFlight(drainNote{}) {
		t.Fatal("a synchronous receipt cannot prove an inherited obligation")
	}
	pinned := last
	pinned.QueuePolicy = "all"
	if !pinned.canJoinFlight(drainNote{}) {
		t.Fatal("unrelated pinned requests must retain normal receipt sharing")
	}
	check(RequestPending)
	last.State = RequestPass
	last.Attempts = 1
	dir := filepath.Join(filepath.Dir(f.store.Dir), "ci")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	attempt := strings.Repeat("e", 32)
	last.Receipt = filepath.Join(dir, attempt+".json")
	write := func(report Report) {
		t.Helper()
		if err := f.store.writeRecord(last); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(last.Receipt, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	report := Report{ID: attempt, Status: "succeeded", Profile: last.Profile, Provenance: &ReceiptProvenance{Version: 1, ProfileSHA256: last.RequiredProfile}, Steps: []StepReport{{Status: "succeeded"}}, Request: &RequestObservation{ID: last.ID, Root: last.Root, Head: last.Head, Base: last.Base, Attempt: 1}}
	write(report)
	check(RequestPass)
	if _, err := f.store.Result(first.ID); err == nil {
		t.Fatal("direct receipt for old commit")
	}
	report.Provenance.ProfileSHA256 = "wrong"
	write(report)
	check("unresolved")
	report.Provenance.ProfileSHA256 = last.RequiredProfile
	report.Scope = "partial"
	write(report)
	check("unresolved")
	report.Scope = ""
	report.Request.Head = first.Head
	write(report)
	check("unresolved")
	report.Request.Head = last.Head
	last.State = RequestFail
	report.Status = "failed"
	report.Steps[0].Status = "failed"
	write(report)
	check(RequestFail)
}

func TestRequiredNamedStandard(t *testing.T) {
	t.Parallel()
	r := QueueRequestRecord{Profile: "coverage", QueueIntent: QueueIntent{QueuePurpose: "required"}, QueuePolicy: "latest-pending", RequiredProfile: strings.Repeat("a", 64), RequiredContract: config.StandardCIContract}
	passed := true
	report := Report{Status: "succeeded", Contract: r.RequiredContract, ContractRevision: config.StandardCIContractRevision, Entrypoint: r.Profile, Scope: "full", Satisfied: &passed, Steps: []StepReport{{Status: "succeeded"}}, Provenance: &ReceiptProvenance{ProfileSHA256: r.RequiredProfile}}
	if !successorPass(r, report) {
		t.Fatal("named standard success")
	}
	report.Scope = "partial"
	if successorPass(r, report) {
		t.Fatal("partial success")
	}
}

func TestRequiredCapacity(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	first := f.recorded(t, requiredCandidate(f.dev, a))
	bdir := f.worktree(t, "independent", a)
	b := f.commit(t, bdir, "b")
	f.recorded(t, IntakeRequest{Dir: bdir, Head: b})
	cdir := f.worktree(t, "another", a)
	c := f.commit(t, cdir, "c")
	denied := f.submit(t, requiredCandidate(cdir, c))
	if denied.Reason != "repository_pending_limit" || denied.Capacity == nil || len(denied.Capacity.Conflicts) != 2 || denied.Capacity.AutomaticRetry {
		t.Fatalf("limit: %+v", denied)
	}
	if denied.Capacity.Limit != 2 || denied.Capacity.Action != "integrate_then_submit" || !strings.Contains(denied.Detail, "Do not retry automatically") {
		t.Fatalf("refusal guidance: %+v %+v", denied, denied.Capacity)
	}
	d := f.commit(t, f.dev, "d")
	next := f.recorded(t, requiredCandidate(f.dev, d))
	f.wantReplaced(t, first.ID, next.ID)
	pinned := requiredCandidate(cdir, c)
	pinned.Policy = "all"
	f.recorded(t, pinned)
}
