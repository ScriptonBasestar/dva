//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func coverageRequired(dir, head string) IntakeRequest {
	return IntakeRequest{Dir: dir, Head: head, Policy: "latest-pending", QueueIntent: QueueIntent{QueuePurpose: "required"}}
}

func coverageFixture(t *testing.T) targetFixture {
	t.Helper()
	f := newTargetFixture(t)
	spec := strings.Replace(intakeConfig, "ci:\n", "ci:\n  queue_target: develop\n", 1)
	spec = strings.Replace(spec, "    plain:\n", `        - name: extra
          run: "true"
    narrow:
      timeout: 1m
      admission: {class: heavy, priority: normal, wait_timeout: 10s}
      steps:
        - name: unit
          run: "true"
    plain:
`, 1)
	writeTreeFile(t, filepath.Join(f.dev, "dva.yml"), spec)
	commitIntakeFixture(t, f.dev, "declare narrow and broad")
	return f
}

func TestInheritedCoverageRequiresReplayableSuccessor(t *testing.T) {
	t.Parallel()
	f := coverageFixture(t)
	a := f.commit(t, f.dev, "first")
	f.integrate(t, a)
	in := IntakeRequest{Dir: f.dev, Profile: "narrow", Head: a, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	old := f.recorded(t, in)
	in.Head, in.Profile = f.commit(t, f.dev, "second"), "full"
	f.integrate(t, in.Head)
	b := f.recorded(t, in)
	f.wantReplaced(t, old.ID, b.ID)
	b = f.record(t, b.ID)
	if _, err := f.store.markRunning(b.ID, "lease", drainNote{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	in.Head = f.commit(t, f.dev, "third")
	f.integrate(t, in.Head)
	c := f.recorded(t, in)
	if !b.sameReplacementScope(c) {
		t.Fatal("ordinary successor should match")
	}
	if n, err := f.store.SupersedeRunning(t.Context(), c.ID); err != nil || n != 0 || f.record(t, b.ID).InterruptBy != "" {
		t.Fatalf("interrupted inherited work: %d %v", n, err)
	}
	c.QueueExpireAfter = "1h"
	if b.sameReplacementScope(c) {
		t.Fatal("expiring successor would lose the inherited check")
	}
}

func TestInheritedCoveragePreservesBase(t *testing.T) {
	f := coverageFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, path, strings.Replace(string(body), "    full:\n", "    full:\n      queue_base_independent: true\n      queue_policy: latest-pending\n", 1))
	commitIntakeFixture(t, f.dev, "independent full")
	base := f.commit(t, f.dev, "base")
	a := f.commit(t, f.dev, "first")
	f.integrate(t, a)
	in := IntakeRequest{Dir: f.dev, Profile: "narrow", Head: a, Base: base, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	old := f.recorded(t, in)
	in.Head, in.Profile = f.commit(t, f.dev, "second"), "full"
	f.integrate(t, in.Head)
	next := f.recorded(t, in)
	f.wantReplaced(t, old.ID, next.ID)
	in.Head, in.Base = f.commit(t, f.dev, "third"), a
	f.integrate(t, in.Head)
	wantRefusal(t, f.submit(t, in), "repository_pending_limit")
	if !next.BaseIndependent || f.record(t, next.ID).State != RequestPending {
		t.Fatal("inherited comparison base lost")
	}
	if got := f.store.ResolveSuccessor(t.Context(), old.ID); got == nil || got.EffectiveResult != RequestPending {
		t.Fatalf("lost original key: %+v", got)
	}
}

func TestIntegratedIntermediateReplay(t *testing.T) {
	t.Parallel()
	f := coverageFixture(t)
	other := f.worktree(t, "topic", headOf(t, f.dev))
	old := f.recorded(t, coverageRequired(other, f.commit(t, other, "exact")))
	writeTreeFile(t, filepath.Join(f.dev, "advance"), "independent")
	commitIntakeFixture(t, f.dev, "advance")
	witness := f.commit(t, f.dev, "exact")
	writeTreeFile(t, filepath.Join(f.dev, "later"), "another")
	commitIntakeFixture(t, f.dev, "later")
	head := headOf(t, f.dev)
	f.integrate(t, head)
	next := f.recorded(t, coverageRequired(f.dev, head))
	f.wantReplaced(t, old.ID, next.ID)
	r := f.record(t, old.ID)
	if r.Coverage == nil || r.Coverage.Target != developTracking || r.Coverage.Witness != witness {
		t.Fatalf("missing intermediate evidence: %+v", r.Coverage)
	}
	r.PendingTarget = ""
	if _, ok := r.Coverage.verify(t.Context(), r, next); !ok {
		t.Fatal("lost stored target")
	}
	r.Coverage.Target = "refs/remotes/origin/other"
	if _, ok := r.Coverage.verify(t.Context(), r, next); ok {
		t.Fatal("accepted unrelated target")
	}
}

func TestIntegratedCoverageRecheck(t *testing.T) {
	t.Parallel()
	f := coverageFixture(t)
	a := f.commit(t, f.dev, "first")
	old := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a, Profile: "narrow", QueueIntent: QueueIntent{QueuePurpose: "required"}})
	other := f.worktree(t, "topic", a)
	b := f.commit(t, other, "second")
	next := f.recorded(t, coverageRequired(other, b))
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.record(t, old.ID).State != RequestPending {
		t.Fatal("covered before integration")
	}
	f.integrate(t, b)
	preview, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || preview.Replacements[old.ID] != next.ID || f.record(t, old.ID).State != RequestPending {
		t.Fatalf("preview %+v %v", preview, err)
	}
	if err := f.store.recheckTargets(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.wantReplaced(t, old.ID, next.ID)
	f.recorded(t, coverageRequired(other, f.commit(t, other, "not integrated")))
	if got := f.record(t, next.ID); !got.targetGroup() || got.State != RequestPending {
		t.Fatalf("lost integrated successor: %+v", got)
	}
	check := func(state string) {
		t.Helper()
		got := f.store.ResolveSuccessor(t.Context(), old.ID)
		if got == nil || got.EffectiveResult != state || got.Satisfied != (state == RequestPass) {
			t.Fatalf("want %s got %+v", state, got)
		}
	}
	check(RequestPending)
	next = f.record(t, next.ID)
	next.State, next.Attempts = RequestPass, 1
	replayReceipt(t, f, &next, "succeeded", next.RequiredProfile, "f")
	check("unresolved")
	body, err := os.ReadFile(next.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	var report Report
	if err := json.Unmarshal(body, &report); err != nil {
		t.Fatal(err)
	}
	write := func(steps ...StepReport) {
		report.Steps = steps
		raw, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(next.Receipt, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	unit := StepReport{Name: "unit", Status: "succeeded"}
	extra := StepReport{Name: "extra", Status: "succeeded"}
	write(unit, unit)
	check("unresolved")
	write(StepReport{Name: "unit", Status: "skipped"}, extra)
	check("unresolved")
	write(unit, extra)
	check(RequestPass)
	if _, err := f.store.Result(old.ID); err == nil {
		t.Fatal("direct result invented")
	}
	report.Status = "failed"
	next.State = RequestFail
	if err := f.store.writeRecord(next); err != nil {
		t.Fatal(err)
	}
	write(StepReport{Name: "unit", Status: "failed"}, extra)
	check(RequestFail)
}

func TestIntegratedCoverageAdmission(t *testing.T) {
	t.Parallel()
	f := coverageFixture(t)
	a := f.commit(t, f.dev, "old")
	f.integrate(t, a)
	old := f.recorded(t, IntakeRequest{Head: a, Dir: f.dev, Profile: "narrow", QueueIntent: QueueIntent{QueuePurpose: "optional"}})
	for i := range heavyBacklogThreshold {
		r := testRecord(fmt.Sprintf("other%d", i))
		r.Version = 1
		r.ID = fmt.Sprintf("20261229T083353Z-%08x", i)
		r.State, r.QueuePurpose, r.Estimate.Class = RequestPending, "optional", "heavy"
		r.RequestedAt = time.Now().UTC()
		r.LiveJoins = new(uint64)
		if err := f.store.writeRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	next := f.recorded(t, coverageRequired(f.dev, a))
	f.wantReplaced(t, old.ID, next.ID)
	if got := f.store.ResolveSuccessor(t.Context(), old.ID); got == nil || got.ResolvedRequestID != next.ID {
		t.Fatalf("same SHA coverage %+v", got)
	}
}

func TestCoverageRejectsDifferentInputs(t *testing.T) {
	t.Parallel()
	old := config.CIProfile{Steps: []config.CIStep{{Name: "unit", Run: "test --locked", DependsOn: []string{"first"}}}}
	for _, change := range []func(*config.CIStep){
		func(s *config.CIStep) { s.Run = "test" },
		func(s *config.CIStep) { s.Environment = map[string]string{"MODE": "partial"} },
		func(s *config.CIStep) { s.DependsOn = nil },
		func(s *config.CIStep) { s.Condition = &config.CICondition{} },
		func(s *config.CIStep) { s.Workdir = "different" },
	} {
		next := old
		next.Steps = []config.CIStep{old.Steps[0]}
		change(&next.Steps[0])
		if coversChecks(old, next) {
			t.Fatal("weaker declaration")
		}
	}
	f := coverageFixture(t)
	a := f.commit(t, f.dev, "a")
	first := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a, Profile: "narrow", QueueIntent: QueueIntent{QueuePurpose: "required"}})
	b := f.commit(t, f.dev, "b")
	next := f.recorded(t, coverageRequired(f.dev, b))
	f.integrate(t, b)
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.QueuePolicy = "all" },
		func(r *QueueRequestRecord) { r.QueuePurpose = "optional" },
		func(r *QueueRequestRecord) { r.Base = a },
		func(r *QueueRequestRecord) { r.EnvFiles = []RequestEnvFile{{Location: "different"}} },
		func(r *QueueRequestRecord) { r.State = RequestRunning },
		func(r *QueueRequestRecord) { n := uint64(1); r.LiveJoins = &n },
	} {
		copy := next
		change(&copy)
		if len(f.store.coveragePlan(t.Context(), []QueueRequestRecord{first}, copy)) > 0 {
			t.Fatal("incompatible successor")
		}
	}
}

func TestIntegratedIndependentBases(t *testing.T) {
	f := coverageFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	spec := string(body)
	for _, name := range []string{"narrow", "full"} {
		spec = strings.Replace(spec, "    "+name+":\n", "    "+name+":\n      queue_base_independent: true\n      queue_policy: latest-pending\n", 1)
	}
	writeTreeFile(t, path, spec)
	commitIntakeFixture(t, f.dev, "independent scopes")
	base := f.commit(t, f.dev, "base")
	a := f.commit(t, f.dev, "first")
	f.integrate(t, a)
	in := IntakeRequest{Dir: f.dev, Profile: "narrow", Head: a, Base: base, QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	old := f.recorded(t, in)
	in.Head, in.Profile, in.Base = f.commit(t, f.dev, "next"), "full", a
	f.integrate(t, in.Head)
	next := f.recorded(t, in)
	f.wantReplaced(t, old.ID, next.ID)
	if got := f.store.ResolveSuccessor(t.Context(), old.ID); got == nil || got.EffectiveResult != RequestPending {
		t.Fatal(got)
	}
	old.CoverageBaseBound = true
	if integratedScope(old, next) {
		t.Fatal("inherited base moved")
	}
	old.CoverageBaseBound = false
	next.BaseIndependent = false
	if integratedScope(old, next) {
		t.Fatal("one-sided consent")
	}
}

func TestIntegratedBatchPreviewDoesNotSubmit(t *testing.T) {
	f := coverageFixture(t)
	f.git(t, f.root, "remote", "add", "origin", f.root)
	f.git(t, f.dev, "switch", "--detach")
	f.git(t, f.root, "switch", "develop")
	a := f.commit(t, f.root, "first")
	f.integrate(t, a)
	f.git(t, f.root, "branch", "--set-upstream-to=origin/develop", "develop")
	in := IntakeRequest{Dir: f.root, Head: a, Profile: "full", QueueIntent: QueueIntent{QueuePurpose: "optional"}}
	first := f.recorded(t, in)
	in.Head, in.Profile = f.commit(t, f.root, "second"), "narrow"
	f.integrate(t, in.Head)
	second := f.seedPending(t, in)
	tip := f.commit(t, f.root, "tip")
	f.integrate(t, tip)
	preview, err := f.store.PreviewConsolidation(t.Context())
	if err != nil || preview.BatchIncomplete || len(preview.Integrated) != 1 || preview.Integrated[0].Head != tip || len(preview.Integrated[0].IDs) != 2 || preview.Saved != 0 {
		t.Fatalf("preview %+v %v", preview, err)
	}
	for _, id := range []string{first.ID, second.ID} {
		if f.record(t, id).State != RequestPending {
			t.Fatal(id)
		}
	}
	in.Head, in.Profile = tip, "full"
	next := f.recorded(t, in)
	f.wantReplaced(t, first.ID, next.ID)
	f.wantReplaced(t, second.ID, next.ID)
}

func TestLocalQueueContextLeavesPromisedConfigMissing(t *testing.T) {
	f := newTargetFixture(t)
	f.git(t, f.root, "config", "uploadpack.allowFilter", "true")
	dir := filepath.Join(t.TempDir(), "partial")
	f.git(t, f.root, "clone", "--no-local", "--filter=blob:none", "--no-checkout", f.root, dir)
	head := headOf(t, f.root)
	missing := func() bool { return runGit(dir, "--no-lazy-fetch", "cat-file", "-e", head+":dva.yml") != nil }
	if !missing() {
		t.Fatal("fixture already has config")
	}
	// A working copy permits discovery, but the pinned config must come from Git.
	writeIntakeFile(t, filepath.Join(dir, "dva.yml"), intakeConfig)
	ctx := localQueueContext(t.Context())
	if kind, _, _ := headObject(ctx, dir, head, "dva.yml"); kind == "blob" {
		t.Fatal("preview read a promised object")
	}
	if _, rejected, err := prepareQueueRequest(ctx, IntakeRequest{Dir: dir, Head: head, Profile: "full", QueueIntent: QueueIntent{QueuePurpose: "optional"}}, nil); err == nil && rejected == nil {
		t.Fatal("accepted missing input")
	}
	if !missing() {
		t.Fatal("preview hydrated a partial clone")
	}
}

func TestCoverageThroughStage(t *testing.T) {
	old := config.CIProfile{Steps: []config.CIStep{{Name: "setup", Run: "setup"}, {Name: "unit", Run: "unit", DependsOn: []string{"setup"}}}}
	next := config.CIProfile{Steps: []config.CIStep{old.Steps[0], {Name: "build", Run: "build", DependsOn: []string{"setup"}}, {Name: "unit", Run: "unit", DependsOn: []string{"build"}}}}
	if !coversChecks(old, next) {
		t.Fatal("missing transitive dependency")
	}
	next.Steps[1].DependsOn = nil
	if coversChecks(old, next) {
		t.Fatal("lost setup dependency")
	}
}

func TestLightCoverageAtAdmission(t *testing.T) {
	f := coverageFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, path, strings.ReplaceAll(string(raw), "class: heavy", "class: light"))
	commitIntakeFixture(t, f.dev, "light declarations")
	a := f.commit(t, f.dev, "old")
	f.integrate(t, a)
	old := f.recorded(t, IntakeRequest{Head: a, Dir: f.dev, Profile: "narrow", QueueIntent: QueueIntent{QueuePurpose: "optional"}})
	b := f.commit(t, f.dev, "new")
	f.integrate(t, b)
	next := f.recorded(t, coverageRequired(f.dev, b))
	f.wantReplaced(t, old.ID, next.ID)
}
