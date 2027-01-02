//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// drainFixture is a committed repository with one pending request, a host
// policy and schedule outside it, and drain state in private directories.
// The clock is in the open window and the host is idle.
type drainFixture struct {
	intakeFixture
	paths    drainPaths
	opts     DrainOptions
	rec      QueueRequestRecord
	runs     []Options
	runCalls int
}

func newDrainFixture(t *testing.T) *drainFixture {
	t.Helper()
	return newDrainFixtureWith(t, nil)
}

// newDrainFixtureWith commits files (see newIntakeFixture) before the request
// is recorded.
func newDrainFixtureWith(t *testing.T, files map[string]string) *drainFixture {
	t.Helper()
	idleDeviceFixture(t)
	f := newIntakeFixture(t, files)
	for _, name := range append([]string{ScheduleEnv}, drainDisqualifyingEnv...) {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	rec := f.recorded(t, IntakeRequest{})
	oldNow, oldSample, oldAcquire, oldRun, oldWrite := queueNow, sampleHost, drainAcquire, drainRun, drainWriteFlight
	open := kst(t, "03:00")
	queueNow = func() time.Time { return open }
	sampleHost = func() HostSample { return idleHost }
	t.Cleanup(func() {
		queueNow, sampleHost, drainAcquire, drainRun, drainWriteFlight = oldNow, oldSample, oldAcquire, oldRun, oldWrite
	})
	outside := t.TempDir()
	policy := filepath.Join(outside, "policy.json")
	writeIntakeFile(t, policy, drainTestPolicyJSON)
	d := &drainFixture{intakeFixture: f, rec: rec}
	d.paths = drainPaths{Drain: filepath.Join(outside, "drain"), Store: f.store, Claims: filepath.Join(outside, "claims"), State: filepath.Join(outside, "state")}
	d.opts = DrainOptions{PolicyPath: policy, SchedulePath: writeSchedule(t, adrSchedule), Output: t.Output()}
	return d
}

func (d *drainFixture) drain(t *testing.T, ctx context.Context) DrainDocument {
	t.Helper()
	doc := runDrain(ctx, d.opts, func() (drainPaths, error) { return d.paths, nil })
	if doc.ExitCode != DrainStateExit(doc.State) {
		t.Fatalf("document exit_code %d differs from the exit of %s", doc.ExitCode, doc.State)
	}
	return doc
}

// stubRun makes the run seam report status with one started step of the
// same status and write the receipt the drain records.
func (d *drainFixture) stubRun(t *testing.T, status string, uncertain bool) {
	t.Helper()
	d.stubSteps(t, status, uncertain, StepReport{Name: "unit", Status: status, StartedAt: time.Now()})
}

// stubSteps makes the run seam report status with steps and write the
// receipt the drain records.
func (d *drainFixture) stubSteps(t *testing.T, status string, uncertain bool, steps ...StepReport) {
	t.Helper()
	drainRun = func(_ context.Context, opts Options) (Report, error) {
		d.runCalls++
		d.runs = append(d.runs, opts)
		r := Report{ID: "0123456789abcdef0123456789abcdef", Profile: opts.ProfileName, Status: status, Steps: steps, CleanupUncertain: uncertain}
		r.Attestation.Commit = d.rec.Head
		writeIntakeFile(t, filepath.Join(opts.StateDir, r.ID+".json"), "{}\n")
		return r, nil
	}
}

func (d *drainFixture) record(t *testing.T) QueueRequestRecord {
	t.Helper()
	rec, err := d.store.Get(d.rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func (d *drainFixture) treeEntries(t *testing.T) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(d.paths.dirs().Worktrees)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return entries
}

func TestDrainStateExit(t *testing.T) {
	for state, want := range map[string]int{
		DrainLoadHigh: 0, DrainIdle: 0, DrainDeferred: 0, DrainContended: 0, DrainAlreadyRunning: 0, DrainSelfQuarantined: 0, DrainReady: 0,
		DrainQuarantineBlocked: 3, DrainJoinCheckError: 3, DrainWorktreeRetained: 3,
		DrainSignaled: 4, DrainConfigError: 2, DrainStoreError: 5, "unheard": 1,
	} {
		if got := DrainStateExit(state); got != want {
			t.Errorf("DrainStateExit(%s) = %d, want %d", state, got, want)
		}
	}
}

// Environment, policy and schedule refusals change nothing: no drain
// directory and the request untouched.
func TestDrainRefusesBeforeChangingAnything(t *testing.T) {
	// Every refusal must leave the request and drain directory unchanged, so
	// one committed request can safely serve the sequential cases.
	fixture := newDrainFixture(t)
	cases := map[string]func(t *testing.T, d *drainFixture){
		"no policy":   func(_ *testing.T, d *drainFixture) { d.opts.PolicyError = errors.New("no resource policy") },
		"no schedule": func(_ *testing.T, d *drainFixture) { d.opts.SchedulePath = "" },
		"max_heavy 0": func(t *testing.T, d *drainFixture) {
			writeIntakeFile(t, d.opts.PolicyPath, `{"capacity":4,"max_running":3,"max_heavy":0,"weights":{"heavy":2,"light":1},"aging_interval":"5m"}`)
		},
		// A git whose cat-file has no -Z (the TestCheckCatFileNUL text).
		"git cat-file without -Z": func(t *testing.T, _ *drainFixture) {
			bin := t.TempDir()
			script := "#!/bin/sh\ncat <<'EOF'\nusage: git cat-file <type> <object>\n\n    -e                    check if <object> exists\n    -z                    input is NUL-delimited\nEOF\nexit 129\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
		},
	}
	for _, name := range drainDisqualifyingEnv {
		cases[name] = func(t *testing.T, _ *drainFixture) { t.Setenv(name, "x") }
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			copy := *fixture
			d := &copy
			t.Cleanup(func() { writeIntakeFile(t, d.opts.PolicyPath, drainTestPolicyJSON) })
			setup(t, d)
			doc := d.drain(t, context.Background())
			if doc.State != DrainConfigError || doc.ExitCode != 2 || doc.Detail == "" {
				t.Fatalf("document = %+v, want config_error 2", doc)
			}
			if _, err := os.Lstat(d.paths.Drain); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("drain directory after a refusal: %v", err)
			}
			if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 || rec.Reason != "" {
				t.Fatalf("record after a refusal = %+v", rec)
			}
		})
	}
}

func TestDrainSecondDrainIsAlreadyRunning(t *testing.T) {
	d := newDrainFixture(t)
	if err := makeDrainDirs(d.paths); err != nil {
		t.Fatal(err)
	}
	held, err := openOrCreatePrivate(filepath.Join(d.paths.Drain, "drain.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	if err := tryLock(held); err != nil {
		t.Fatal(err)
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainAlreadyRunning || doc.ExitCode != 0 {
		t.Fatalf("document = %+v, want already_running 0", doc)
	}
	if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 {
		t.Fatalf("record = %+v", rec)
	}
}

func TestDrainDryRunOrdersRecoveredRetryAfterPending(t *testing.T) {
	d := newDrainFixture(t)
	other := submitTestRecord(t, d.store, "other")
	now := queueNow()
	for _, item := range []struct {
		id string
		at time.Time
	}{{d.rec.ID, now.Add(-2 * time.Hour)}, {other.ID, now.Add(-time.Hour)}} {
		if _, err := d.store.update(item.id, func(r *QueueRequestRecord) error {
			r.RequestedAt = item.at
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.store.markRunning(d.rec.ID, "", drainNote{}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	d.opts.DryRun = true
	doc := d.drain(t, context.Background())
	if len(doc.Candidates) != 2 || doc.Candidates[0].RequestID != other.ID || doc.Candidates[1].RequestID != d.rec.ID {
		t.Fatalf("dry-run candidate order = %+v", doc.Candidates)
	}
	if !doc.Candidates[1].RetryQueuedAt.Equal(now) {
		t.Fatalf("dry-run recovery timestamp = %v, want %v", doc.Candidates[1].RetryQueuedAt, now)
	}
	if got := d.record(t); got.State != RequestRunning || !got.RetryQueuedAt.IsZero() {
		t.Fatalf("dry-run changed running record: %+v", got)
	}
}

// --dry-run shows the decision and writes no record, tree, lease or flight.
func TestDrainDryRunChangesNothing(t *testing.T) {
	d := newDrainFixture(t)
	t.Setenv("DVA_CI_SUPERVISOR", "/agent/supervisor")
	d.stubRun(t, "succeeded", false)
	d.opts.DryRun = true
	doc := d.drain(t, context.Background())
	if doc.State != DrainReady || !doc.DryRun || len(doc.Candidates) != 1 || doc.Candidates[0].Decision != "start" || doc.Candidates[0].RequestID != d.rec.ID {
		t.Fatalf("document = %+v", doc)
	}
	if got := doc.Candidates[0]; got.Estimated != d.rec.EffectiveEstimate() || got.EffectiveLimit != "1m15s" {
		t.Fatalf("dry-run cost = %+v", got)
	}
	if d.runCalls != 0 || len(d.treeEntries(t)) != 0 {
		t.Fatalf("dry run ran %d times and left %d tree entries", d.runCalls, len(d.treeEntries(t)))
	}
	if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 || rec.Reason != "" || rec.LeaseClaim != "" {
		t.Fatalf("record after a dry run = %+v", rec)
	}
	if _, err := os.Lstat(lockPath(d.paths.State, "flight", d.rec.Key)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("flight lock after a dry run: %v", err)
	}
	entries, err := os.ReadDir(d.paths.Claims)
	if err == nil && len(entries) != 0 {
		t.Fatalf("dry run left lease state: %v", entries)
	}
}

func TestDrainDryRunStillRefusesOtherExecutionEnvironment(t *testing.T) {
	for _, name := range drainDisqualifyingEnv {
		if name == "DVA_CI_SUPERVISOR" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			d := newDrainFixture(t)
			d.opts.DryRun = true
			t.Setenv(name, "x")
			doc := d.drain(t, context.Background())
			if doc.State != DrainConfigError || doc.ExitCode != 2 {
				t.Fatalf("document = %+v, want config_error 2", doc)
			}
			if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 {
				t.Fatalf("record after a refusal = %+v", rec)
			}
		})
	}
}

// A drain runs the request under its own queue lease with HeldLease, records
// the result and the request observation, removes the tree and offers its
// receipt on the flight record. The record's lease claim is the current
// attempt's, so a finished request holds none.
func TestDrainRunsTheRequestWithAHeldLease(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	stub := drainRun
	var during QueueRequestRecord
	drainRun = func(ctx context.Context, opts Options) (Report, error) {
		during = d.record(t)
		return stub(ctx, opts)
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainIdle || doc.ExitCode != 0 || doc.Processed.Ran != 1 || len(doc.Retained) != 0 {
		t.Fatalf("document = %+v", doc)
	}
	if len(d.runs) != 1 {
		t.Fatalf("runs = %d", len(d.runs))
	}
	opts := d.runs[0]
	if opts.HeldLease == nil || opts.HeldLease.Lease == nil || opts.HeldLease.Class != "heavy" || opts.Request == nil || opts.Request.ID != d.rec.ID || opts.Request.Attempt != 1 || opts.Request.Head != d.rec.Head {
		t.Fatalf("run options held=%+v request=%+v", opts.HeldLease, opts.Request)
	}
	if during.State != RequestRunning || during.LeaseClaim == "" || during.LeaseClaim != opts.HeldLease.Lease.ID() {
		t.Fatalf("record during the run = %+v, want running with the held lease's claim %s", during, opts.HeldLease.Lease.ID())
	}
	if !filepath.IsAbs(opts.Root) || opts.Root == d.rec.Root {
		t.Fatalf("run root %s is not a drain work tree", opts.Root)
	}
	if opts.Request.DetachedExecution {
		t.Fatal("the primary checkout contains the Git common directory")
	}
	if got, ok := lookupCIEnvironment(opts.Env, "DVA_RESOURCE_POLICY"); !ok || got != d.opts.PolicyPath {
		t.Fatalf("step DVA_RESOURCE_POLICY = %q (set %v), want the drain's policy %s", got, ok, d.opts.PolicyPath)
	}
	rec := d.record(t)
	if rec.State != RequestPass || rec.Attempts != 1 || rec.Receipt == "" || rec.LeaseClaim != "" {
		t.Fatalf("record = %+v", rec)
	}
	for _, e := range d.treeEntries(t) {
		if e.IsDir() {
			t.Fatalf("tree %s left after the run", e.Name())
		}
	}
	flight, err := tryFlight(d.paths.State, d.rec.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(flight)
	if record, err := readFlight(flight); err != nil || record.State != "done" || record.Receipt != rec.Receipt {
		t.Fatalf("flight record = %+v %v", record, err)
	}
}

func TestDrainDetachedExecutionReceipt(t *testing.T) {
	for _, tc := range []struct {
		name        string
		files       map[string]string
		localPolicy bool
		policyAlias bool
		want        bool
	}{
		{name: "linked checkout", want: true},
		{name: "requester environment", files: map[string]string{"dva.yml": joinEnvConfig + intakeConfig, ".env": "A=1\n"}},
		{name: "policy inside requester", localPolicy: true},
		{name: "policy through requester symlink", policyAlias: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newDrainFixtureWith(t, tc.files)
			linked := filepath.Join(canonicalScopedRoot(t, t.TempDir()), "linked")
			if err := runGit(d.root, "worktree", "add", "--detach", linked, "HEAD"); err != nil {
				t.Fatal(err)
			}
			// Submit from the linked checkout to an empty store so the primary
			// checkout's request cannot absorb the new submission.
			d.store = RequestStore{Dir: filepath.Join(canonicalScopedRoot(t, t.TempDir()), "requests")}
			d.paths.Store = d.store
			d.rec = d.recorded(t, IntakeRequest{Dir: linked})
			host := canonicalScopedRoot(t, filepath.Dir(d.opts.PolicyPath))
			d.paths.Drain = filepath.Join(host, "drain")
			d.paths.Claims = filepath.Join(host, "claims")
			d.paths.State = filepath.Join(host, "state")
			d.opts.PolicyPath = filepath.Join(host, "policy.json")
			d.opts.SchedulePath = canonicalScopedRoot(t, d.opts.SchedulePath)
			if tc.localPolicy {
				d.opts.PolicyPath = filepath.Join(linked, "policy.json")
				writeIntakeFile(t, d.opts.PolicyPath, drainTestPolicyJSON)
			}
			if tc.policyAlias {
				alias := filepath.Join(linked, "host")
				if err := os.Symlink(host, alias); err != nil {
					t.Fatal(err)
				}
				d.opts.PolicyPath = filepath.Join(alias, "policy.json")
			}
			d.stubRun(t, "succeeded", false)
			if doc := d.drain(t, context.Background()); doc.Processed.Ran != 1 {
				t.Fatalf("drain did not run: %+v", doc)
			}
			opts := d.runs[0]
			data, err := json.Marshal(Report{Root: opts.Root, Status: "running", Request: opts.Request})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), `"detached_execution"`) != tc.want {
				t.Fatalf("unexpected execution marker: %s", data)
			}
			var receipt Report
			if err := json.Unmarshal(data, &receipt); err != nil {
				t.Fatal(err)
			}
			if req := receipt.Request; req == nil || req.DetachedExecution != tc.want || req.Root != d.rec.Root || req.Head != d.rec.Head || req.Attempt != 1 {
				t.Fatalf("unexpected request binding: %+v", req)
			}
		})
	}
}

// A run whose process cleanup was not confirmed quarantines the lease, keeps
// the tree and stops self_quarantined, which a kept tree does not turn into
// worktree_retained.
func TestDrainUncertainCleanupQuarantinesAndKeepsTheTree(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "failed", true)
	doc := d.drain(t, context.Background())
	if doc.State != DrainSelfQuarantined || doc.ExitCode != 0 || len(doc.Retained) != 0 {
		t.Fatalf("document = %+v", doc)
	}
	tree := d.paths.dirs().treePath(drainTreeHash(d.rec.CommonDir))
	if _, err := os.Lstat(tree); err != nil {
		t.Fatalf("quarantined tree: %v", err)
	}
	if rec := d.record(t); rec.State != RequestFail {
		t.Fatalf("record = %+v", rec)
	}
}

// A signal during a run whose cleanup was not confirmed still keeps the
// tree: the drain stops signaled (4), and the tree it kept on purpose is not
// reported as retained. The interrupted run reports canceled, which records
// unknown: at max_attempts (3 in the fixture schedule, two used before) the
// request stays unknown.
func TestDrainSignalDuringUncertainCleanupKeepsTheTree(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "canceled", true)
	if _, err := d.store.update(d.rec.ID, func(r *QueueRequestRecord) error { r.Attempts = 2; return nil }); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	run := drainRun
	drainRun = func(runCtx context.Context, opts Options) (Report, error) {
		cancel()
		return run(runCtx, opts)
	}
	doc := d.drain(t, ctx)
	if doc.State != DrainSignaled || doc.ExitCode != 4 || len(doc.Retained) != 0 || d.runCalls != 1 {
		t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
	}
	tree := d.paths.dirs().treePath(drainTreeHash(d.rec.CommonDir))
	if _, err := os.Lstat(tree); err != nil {
		t.Fatalf("quarantined tree: %v", err)
	}
	if rec := d.record(t); rec.State != RequestUnknown || rec.Attempts != 3 || rec.Reason != "canceled" || rec.LastDrainReason() != "canceled" {
		t.Fatalf("record = %+v, want unknown (canceled) at max_attempts", rec)
	}
}

// A synchronous leader holding the key's flight lock holds the request as
// flight_busy without running it.
func TestDrainHoldsAKeyASynchronousLeaderHolds(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	held, err := tryFlight(d.paths.State, d.rec.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	doc := d.drain(t, context.Background())
	if doc.State != DrainDeferred || doc.Processed.Held != 1 || doc.HoldReasons[ReasonFlightBusy] != 1 || d.runCalls != 0 {
		t.Fatalf("document = %+v, runs %d", doc, d.runCalls)
	}
	if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 {
		t.Fatalf("record = %+v", rec)
	}
	for _, e := range d.treeEntries(t) {
		if e.IsDir() {
			t.Fatalf("tree %s left after flight_busy", e.Name())
		}
	}
}

// A quarantine that blocks admission returns the request to pending, with
// the reason on its drain attempt like every revert, and stops the drain
// with exit 3.
func TestDrainQuarantineBlockedStops(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	drainAcquire = func(context.Context, string, resourceadmission.Policy, string, string, string, resourceadmission.Share) (*resourceadmission.Lease, error) {
		return nil, &resourceadmission.QuarantineBlockedError{ClaimIDs: []string{"c1"}}
	}
	doc := d.drain(t, context.Background())
	if doc.State != DrainQuarantineBlocked || doc.ExitCode != 3 || d.runCalls != 0 {
		t.Fatalf("document = %+v", doc)
	}
	if rec, last := d.lastAttempt(t); rec.State != RequestPending || rec.Attempts != 0 || rec.LeaseClaim != "" || last.Reason != ReasonQuarantineBlocked {
		t.Fatalf("record = %+v", rec)
	}
}

func TestDrainSignaledBeforeAnyRequest(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	doc := d.drain(t, ctx)
	if doc.State != DrainSignaled || doc.ExitCode != 4 || d.runCalls != 0 {
		t.Fatalf("document = %+v", doc)
	}
	// The Git probe takes the signal before the drain directory exists, so
	// a cut probe changes nothing (card 639 «drain 한 번» 1).
	if _, err := os.Lstat(d.paths.Drain); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("drain directory after a cut probe: %v", err)
	}
	if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 || rec.LeaseClaim != "" {
		t.Fatalf("record after a cut probe = %+v", rec)
	}
}

// A signal that arrives after the Git probe passed is the loop's: the drain
// stops signaled before it samples the host for a request (card 639 «drain
// 한 번» 6). A candidate the loop let through would also end signaled, at
// its reachability check, so the test pins the loop by the sample it never
// takes.
func TestDrainSignaledAfterSetupBeforeAnyRequest(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	samples, sample := 0, sampleHost
	sampleHost = func() HostSample {
		samples++
		return sample()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	doc := runDrain(ctx, d.opts, func() (drainPaths, error) {
		cancel()
		return d.paths, nil
	})
	if doc.State != DrainSignaled || doc.ExitCode != 4 || d.runCalls != 0 || samples != 0 {
		t.Fatalf("document = %+v after %d host samples, want signaled before any", doc, samples)
	}
	if rec := d.record(t); rec.State != RequestPending || rec.Attempts != 0 || rec.LeaseClaim != "" {
		t.Fatalf("record after a signal before any request = %+v", rec)
	}
}

// Only the Git probe runs under the signal: a policy refusal that meets a
// signal is still the refusal, and nothing changes.
func TestDrainSetupRefusalUnderASignalIsConfigError(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	d.opts.PolicyError = errors.New("no resource policy")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	doc := d.drain(t, ctx)
	if doc.State != DrainConfigError || doc.ExitCode != 2 || d.runCalls != 0 {
		t.Fatalf("document = %+v, want config_error 2", doc)
	}
	if _, err := os.Lstat(d.paths.Drain); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("drain directory after a refusal: %v", err)
	}
}

func TestShortLightDrainUnderLoad(t *testing.T) {
	spec := strings.Replace(intakeConfig, "class: heavy", "class: light", 1)
	spec = strings.Replace(spec, "timeout: 1m", "timeout: 10s", 1)
	d := newDrainFixtureWith(t, map[string]string{"dva.yml": spec})
	d.stubRun(t, "succeeded", false)
	now := kst(t, "17:00")
	queueNow = func() time.Time { return now }
	sampleHost = func() HostSample {
		return HostSample{CPUs: 8, Load5: 10, pressureReason: func() string { return "" }}
	}
	d.opts.DryRun = true
	doc := d.drain(t, t.Context())
	if doc.State != DrainReady || len(doc.Candidates) != 1 || doc.Candidates[0].Decision != "start" || d.runCalls != 0 {
		t.Fatalf("dry run: %+v", doc)
	}
	d.opts.DryRun = false
	doc = d.drain(t, t.Context())
	if d.runCalls != 1 || d.record(t).State != RequestPass || doc.Processed.Ran != 1 {
		t.Fatalf("drain: %+v, record: %+v", doc, d.record(t))
	}
}

// An overloaded host stops the drain before it takes a request.
func TestDrainLoadHigh(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	sampleHost = func() HostSample { return HostSample{Err: errors.New("no sample")} }
	doc := d.drain(t, context.Background())
	if doc.State != DrainLoadHigh || doc.ExitCode != 0 || d.runCalls != 0 {
		t.Fatalf("document = %+v", doc)
	}
}

func TestDrainLiveLoadRefusalFiltersRemainingHeavyRequests(t *testing.T) {
	d := newDrainFixture(t)
	d.stubRun(t, "succeeded", false)
	other := newIntakeFixture(t, nil)
	second := d.recorded(t, IntakeRequest{Dir: other.root})
	now := kst(t, "16:30")
	queueNow = func() time.Time { return now }
	samples := 0
	sampleHost = func() HostSample {
		samples++
		if samples == 1 {
			return idleHost
		}
		// No pressure probe, so recovery cannot start a new turn.
		return HostSample{CPUs: 8, Load5: 8}
	}
	doc := d.drain(t, t.Context())
	if doc.State != DrainDeferred || doc.HoldReasons["load"] != 2 || samples != 2 || d.runCalls != 0 {
		t.Fatalf("want one turn sample and one checkout recheck, got %d samples: %+v", samples, doc)
	}
	for _, id := range []string{d.rec.ID, second.ID} {
		r, err := d.store.Get(id)
		if err != nil || r.State != RequestPending || r.Attempts != 0 || r.LeaseClaim != "" {
			t.Fatalf("expected unclaimed pending request %s: %+v, %v", id, r, err)
		}
	}
}

func TestFocusBatchSharesOnlyHeavyRefusals(t *testing.T) {
	s := mustSchedule(t, adrSchedule).ForAsyncDrain()
	s.FocusHeavyWorkers = 1
	d := drainer{sched: s}
	now := kst(t, "12:00")
	limits := ProfileLimits{Timeout: time.Minute, WaitTimeout: time.Minute}
	d.setFilterHost(HostSample{CPUs: 8, Load5: 8})
	pick := func(at time.Time, heavy bool, host HostSample) drainDecision {
		t.Helper()
		p, err := d.filterPick(at, heavy, limits, host)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := pick(now, true, d.host); p.preclaimHold != holdCPULoad || d.focusHold.preclaimHold != holdCPULoad {
		t.Fatalf("missing shared refusal: %+v", p)
	}
	limits.Timeout *= 2
	if p := pick(now, true, d.host); p.Start || p.preclaimHold != holdCPULoad {
		t.Fatalf("lost heavy refusal: %+v", p)
	}
	if _, err := d.filterPick(now, true, ProfileLimits{}, d.host); err == nil {
		t.Fatal("shared hold masked invalid limits")
	}
	if !pick(now, false, d.host).Start || !pick(kst(t, "03:00"), true, d.host).Start {
		t.Fatal("shared refusal crossed class or window")
	}
	d.activeIdle = &idleProof{}
	if !pick(now, true, idleHost).Start {
		t.Fatal("idle candidate did not use its own sample")
	}
	d.activeIdle = nil
	d.setFilterHost(idleHost)
	if !pick(now, true, d.host).Start {
		t.Fatal("old refusal survived a new sample")
	}
}

func TestFilterBatchRefreshContinuesWithNextCandidate(t *testing.T) {
	oldNow, oldHost := queueNow, sampleHost
	t.Cleanup(func() { queueNow, sampleHost = oldNow, oldHost })
	now := kst(t, "12:00")
	queueNow = func() time.Time { return now }
	samples := 0
	sampleHost = func() HostSample { samples++; return idleHost }
	s := mustSchedule(t, adrSchedule).ForAsyncDrain()
	s.FocusHeavyWorkers = 1
	d := drainer{sched: s}
	d.setFilterHost(HostSample{CPUs: 8, Load5: 8})
	next := func() bool {
		pick, err := d.filterPick(now, true, ProfileLimits{Timeout: time.Minute, WaitTimeout: time.Minute}, d.filterSample(t.Context()))
		if err != nil {
			t.Fatal(err)
		}
		return pick.Start
	}
	if next() {
		t.Fatal("busy batch admitted heavy work")
	}
	now = now.Add(filterSampleLifetime - time.Second)
	if next() || samples != 0 {
		t.Fatal("refusal changed before refresh")
	}
	now = now.Add(time.Second)
	if !next() || samples != 1 {
		t.Fatal("old refusal hid a runnable tail candidate")
	}
	now = now.Add(-time.Minute)
	if !next() || samples != 2 {
		t.Fatal("clock reversal reused a future sample")
	}
}

func TestHeavyPressureBatchKeepsWindowChecks(t *testing.T) {
	if !pressureSupported() {
		t.Skip("no pressure probe")
	}
	d := drainer{sched: mustSchedule(t, adrSchedule).ForAsyncDrain()}
	calls := 0
	host := HostSample{CPUs: 8, pressureReason: func() string { calls++; return "warning" }}
	d.setFilterHost(host)
	pick := func(at string, duration time.Duration) drainDecision {
		p, err := d.filterPick(kst(t, at), true, ProfileLimits{Timeout: duration, WaitTimeout: time.Minute}, host)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for range 2 {
		if p := pick("03:00", time.Minute); p.preclaimHold != holdPressure {
			t.Fatal(p)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	if p := pick("03:00", 10*time.Hour); p.preclaimHold != holdFocusBoundary {
		t.Fatal(p)
	}
	d.setFilterHost(host)
	if p := pick("03:00", time.Minute); p.preclaimHold != holdPressure || calls != 2 {
		t.Fatal(p, calls)
	}
}
