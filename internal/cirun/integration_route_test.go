//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

const routeConfig = `ci:
  contract: standard
  dev: {steps: [{name: quick, run: "true"}]}
  commit: {steps: [{name: staged, run: "true"}]}
  full: {steps: [{name: all, run: "true"}]}
  integrate:
    fresh: true
    timeout: 1m
    admission: {class: heavy, priority: normal, wait_timeout: 10s}
    steps: [{name: unit, run: "true"}]
`

func routeFixture(t *testing.T) (intakeFixture, IntegrationRoute) {
	t.Helper()
	f := newIntakeFixture(t, map[string]string{config.FileName: routeConfig})
	f.store.Dir = filepath.Join(canonicalScopedRoot(t, filepath.Dir(f.store.Dir)), "requests")
	base := headOf(t, f.root)
	writeIntakeFile(t, filepath.Join(f.root, "src/input"), "changed\n")
	commitIntakeFixture(t, f.root, "candidate")
	return f, IntegrationRoute{Dir: f.root, Head: headOf(t, f.root), Base: base, PolicyPath: filepath.Join(t.TempDir(), "missing")}
}

func TestIntegrationRouteCapacityAndCleanInputs(t *testing.T) {
	f, route := routeFixture(t)
	check := func(want string) {
		t.Helper()
		got, err := f.store.RouteIntegration(t.Context(), route)
		if err != nil || got.Decision != want || got.RequestID != "" || got.Head != route.Head || got.Base != route.Base || got.Schema != "dva-ci-route/1" {
			t.Fatalf("want %s, got %+v (%v)", want, got, err)
		}
	}
	check("wait")
	route.RemoteLimit, route.RemoteRunning, route.RemotePending = 2, 1, 0
	check("remote")
	route.RemotePending = 1
	check("wait")
	route.RequestID = "20261231T010000Z-12345678"
	got, err := f.store.RouteIntegration(t.Context(), route)
	if err != nil || got.Decision != "failed" || got.RequestID != route.RequestID {
		t.Fatalf("missing local request was routed again: %+v %v", got, err)
	}
	route.RequestID = ""
	route.RemoteLimit, route.RemoteRunning, route.RemotePending = 2, 0, 0
	writeIntakeFile(t, filepath.Join(f.root, "untracked"), "dirty")
	if _, err := f.store.RouteIntegration(t.Context(), route); err == nil {
		t.Fatal("routed a dirty checkout")
	}
	rows, err := f.store.List(true)
	if err != nil || len(rows) != 0 {
		t.Fatalf("unexpected local requests: %+v (%v)", rows, err)
	}
}

func TestIntegrationRouteLockedAdmission(t *testing.T) {
	t.Setenv("CI", "")
	t.Setenv("CLAUDE_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "submitter")
	f, route := routeFixture(t)
	rec, refusal, err := prepareQueueRequest(t.Context(), IntakeRequest{Dir: f.root, Profile: "integrate", Head: route.Head, Base: route.Base, QueueIntent: QueueIntent{QueuePurpose: "required"}}, nil)
	if err != nil || refusal != nil {
		t.Fatalf("prepare: %+v %v", refusal, err)
	}
	d := RouteDecision{Head: route.Head, Base: route.Base}
	type response struct {
		result RouteDecision
		err    error
	}
	results := make(chan response, 2)
	for range 2 {
		go func() {
			got, err := f.store.routeSubmit(t.Context(), route, d, rec, Options{}, Attestation{}, QueueSubmission{QueueIntent: rec.QueueIntent}, "")
			results <- response{got, err}
		}()
	}
	first, second := <-results, <-results
	if first.err != nil || second.err != nil || first.result.Decision != "local" || second.result.Decision != "local" || first.result.RequestID == "" || first.result.RequestID != second.result.RequestID {
		t.Fatalf("two contenders: %+v %+v", first, second)
	}
	rows, err := f.store.List(true)
	if err != nil || len(rows) != 1 || rows[0].QueuePolicy != "all" || rows[0].QueuePurpose != "required" || rows[0].Head != route.Head || rows[0].Base != route.Base {
		t.Fatalf("durable request: %+v %v", rows, err)
	}
	route.RemoteLimit = 1
	t.Setenv("CODEX_THREAD_ID", "observer")
	observed, err := f.store.RouteIntegration(t.Context(), route)
	if err != nil || observed.Decision != "local" || observed.RequestID != rows[0].ID {
		t.Fatalf("existing request: %+v %v", observed, err)
	}
	if _, err := f.store.CancelOwnSession(observed.RequestID, ""); !errors.Is(err, ErrRequestNotCancellable) {
		t.Fatalf("lookup granted cancellation: %v", err)
	}
	t.Setenv("CODEX_THREAD_ID", "submitter")
	if got, err := f.store.CancelOwnSession(observed.RequestID, ""); err != nil || got.State != RequestCancelled {
		t.Fatalf("route submitter could not cancel: %+v %v", got, err)
	}
}

func TestIntegrationRouteVerifiedReceipt(t *testing.T) {
	f, route := routeFixture(t)
	route.RemoteLimit = 1
	rec := f.recorded(t, IntakeRequest{Profile: "integrate", Head: route.Head, Base: route.Base, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	dc, _, skip := resolveDrainConfig(t.Context(), rec, rec.Top, nil)
	if skip != nil {
		t.Fatal(skip)
	}
	a, err := fingerprint(t.Context(), rec.Top)
	if err != nil {
		t.Fatal(err)
	}
	a.After = a.Before
	dc.opts.Request = &RequestObservation{ID: rec.ID, Root: rec.Root, Head: rec.Head, Base: rec.Base, Attempt: 1}
	p, err := receiptProvenance(dc.opts)
	if err != nil || p.EngineSHA256 == "" {
		t.Fatalf("provenance: %+v %v", p, err)
	}
	pass := true
	report := Report{ID: "0123456789abcdef0123456789abcdef", Root: rec.Root, Profile: "integrate", Entrypoint: "integrate", Status: "succeeded", Scope: "full", Contract: config.StandardCIContract, ContractRevision: config.StandardCIContractRevision, Satisfied: &pass, Request: dc.opts.Request, Provenance: p, Attestation: a, Fresh: true, Steps: []StepReport{{Name: "unit", Status: "succeeded"}}}
	path := filepath.Join(filepath.Dir(f.store.Dir), "ci", report.ID+".json")
	if err := os.Mkdir(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(r Report) {
		t.Helper()
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(report)
	if _, err := f.store.update(rec.ID, func(r *QueueRequestRecord) error {
		r.State, r.Attempts, r.Receipt = RequestPass, 1, path
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		got, err := f.store.RouteIntegration(t.Context(), route)
		if err != nil || got.Decision != want || got.RequestID != rec.ID {
			t.Fatalf("want %s, got %+v %v", want, got, err)
		}
	}
	check("reuse")
	route.RequestID = rec.ID
	check("reuse")
	for _, tc := range []struct {
		name   string
		mutate func(*Report)
	}{
		{"engine", func(r *Report) { r.Provenance.EngineSHA256 = "other" }},
		{"legacy", func(r *Report) { r.Provenance.EngineSHA256 = "" }},
		{"config", func(r *Report) { r.Provenance.ConfigPath = "other.yml" }},
		{"trigger", func(r *Report) { r.Provenance.Trigger = "direct" }},
		{"profile", func(r *Report) { r.Provenance.ProfileSHA256 = "other" }},
		{"base", func(r *Report) { r.Request.Base = route.Head }},
		{"contract", func(r *Report) { r.ContractRevision = "old" }},
		{"partial", func(r *Report) { r.Scope = "partial" }},
		{"input", func(r *Report) { r.Attestation.After = "other" }},
		{"steps", func(r *Report) { r.Steps = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := report
			request, provenance := *report.Request, *report.Provenance
			changed.Request, changed.Provenance = &request, &provenance
			tc.mutate(&changed)
			write(changed)
			check("failed")
		})
	}
	write(report)
	if _, err := f.store.update(rec.ID, func(r *QueueRequestRecord) error { r.State = RequestFail; return nil }); err != nil {
		t.Fatal(err)
	}
	check("failed")
}

func TestIntegrationRouteDrainedSuccess(t *testing.T) {
	f, route := routeFixture(t)
	idleDeviceFixture(t)
	oldNow, oldSample := queueNow, sampleHost
	open := kst(t, "03:00")
	queueNow = func() time.Time { return open }
	sampleHost = func() HostSample { return idleHost }
	t.Cleanup(func() { queueNow, sampleHost = oldNow, oldSample })
	for _, name := range drainDisqualifyingEnv {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	root := filepath.Dir(f.store.Dir)
	route.PolicyPath = filepath.Join(root, "policy.json")
	writeIntakeFile(t, route.PolicyPath, drainTestPolicyJSON)
	route.SchedulePath = writeSchedule(t, adrSchedule)
	rec := f.recorded(t, IntakeRequest{Profile: "integrate", Head: route.Head, Base: route.Base, QueueIntent: QueueIntent{QueuePurpose: "required"}})
	paths := drainPaths{Drain: filepath.Join(root, "drain"), Store: f.store, Claims: filepath.Join(root, "claims"), State: filepath.Join(root, "ci")}
	doc := runDrain(t.Context(), DrainOptions{PolicyPath: route.PolicyPath, SchedulePath: route.SchedulePath, Output: t.Output()}, func() (drainPaths, error) { return paths, nil })
	if doc.State != DrainIdle || doc.Processed.Ran != 1 {
		t.Fatalf("drain: %+v", doc)
	}
	got, err := f.store.RouteIntegration(t.Context(), route)
	if err != nil || got.Decision != "reuse" || got.RequestID != rec.ID {
		t.Fatalf("real receipt: %+v %v", got, err)
	}
}

func TestRouteFitsHostLimits(t *testing.T) {
	p := drainTestPolicy()
	est := RequestEstimate{Class: "heavy"}
	if !routeFits(est, p, nil) {
		t.Fatal("empty host should admit one heavy request")
	}
	for _, claim := range []resourceadmission.StatusEntry{
		{State: "running", Liveness: "held", Class: "heavy"},
		{State: "waiting", Liveness: "held", Class: "light"},
		{State: "quarantined", Liveness: "unknown", Class: "light"},
		{State: "running", Liveness: "held", Class: "light", Pool: resourceadmission.QueuePool, Cores: 1},
	} {
		if routeFits(est, p, []resourceadmission.StatusEntry{claim}) {
			t.Fatalf("ignored claim %+v", claim)
		}
	}
}
