//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// drainTestPolicy is the policy the queue fixture writes: capacity 4 gives a
// queue point share of 2, so one heavy job fits.
func drainTestPolicy() resourceadmission.Policy {
	return resourceadmission.Policy{Capacity: 4, MaxRunning: 3, MaxHeavy: 1, Weights: map[string]int{"heavy": 2, "light": 1}, WorkerLimits: map[string]int{"heavy": 4, "light": 1}, AgingInterval: "5m"}
}

const drainTestPolicyJSON = `{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m","worker_limits":{"heavy":4,"light":1}}`

// recorded submits one request from dir and returns its record.
func (f intakeFixture) recorded(t *testing.T, in IntakeRequest) QueueRequestRecord {
	t.Helper()
	in.CheckDirty = true
	res := f.submit(t, in)
	if res.Intake != IntakeRecorded || res.Record == nil {
		t.Fatalf("submit = %+v, want a recorded request", res)
	}
	return *res.Record
}

// drainTree adds a drain work tree of rec at a path apart from the requester.
func drainTree(t *testing.T, rec QueueRequestRecord) string {
	t.Helper()
	tree := filepath.Join(t.TempDir(), "tree")
	if err := addTree(context.Background(), rec.CommonDir, tree, rec.Head); err != nil {
		t.Fatalf("add drain tree: %v", err)
	}
	t.Cleanup(func() { _ = runGit(rec.CommonDir, "worktree", "remove", "--force", tree) })
	return tree
}

func wantDrainSkip(t *testing.T, skip *drainSkip, reason string) {
	t.Helper()
	if skip == nil || skip.Reason != reason {
		t.Fatalf("readDrainConfig skip = %v, want %s", skip, reason)
	}
}

// The head config classes a drain refuses, and the order between two rules
// one profile breaks (dva TASK-639 «drain 한 번» 4.2). Admission with an OCI,
// child_ci or host_slot step does not load (internal/config/ci.go,
// ISSUE-626), so each is config_error.
func TestReadDrainConfigClassifiesTheHeadProfile(t *testing.T) {
	admission := "      admission:\n        class: heavy\n        priority: normal\n        wait_timeout: 10s\n"
	step := "          run: \"true\"\n"
	// Each case reads the same recorded commit and replaces only the config in
	// the disposable drain tree. Keeping that immutable fixture avoids seven
	// independent Git repositories and worktree setups.
	f := newIntakeFixture(t, nil)
	rec := f.recorded(t, IntakeRequest{})
	tree := drainTree(t, rec)
	childCI := step + "          child_ci: independent-root\n"
	hostSlot := step + "          host_slot: true\n"
	oci := "          oci:\n            image: example.invalid/app@sha256:" + strings.Repeat("0", 64) + "\n            argv: [\"true\"]\n"
	const nestedChild, slotCombined, ociRefused = "admission does not support nested child CI", "profile admission and host_slot cannot be combined", "admission does not support OCI"
	for _, tc := range []struct {
		name, reason, detail string
		edit                 func(string) string
	}{
		{"no admission", ReasonAdmissionRequired, "", func(c string) string { return strings.Replace(c, admission, "", 1) }},
		{"no admission and child_ci", ReasonAdmissionRequired, "", func(c string) string {
			return strings.Replace(strings.Replace(c, admission, "", 1), step, childCI, 1)
		}},
		{"oci", ReasonConfigError, ociRefused, func(c string) string { return strings.Replace(c, step, oci, 1) }},
		{"child_ci", ReasonConfigError, nestedChild, func(c string) string { return strings.Replace(c, step, childCI, 1) }},
		{"child_ci and host_slot", ReasonConfigError, nestedChild, func(c string) string {
			return strings.Replace(c, step, childCI+"          host_slot: true\n", 1)
		}},
		{"host_slot", ReasonConfigError, slotCombined, func(c string) string { return strings.Replace(c, step, hostSlot, 1) }},
		{"cores above the queue share", resourceadmission.ReasonExceedsQueueShare, "", func(c string) string {
			return strings.Replace(c, "wait_timeout: 10s\n", "wait_timeout: 10s\n        cores: 4096\n", 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeIntakeFile(t, filepath.Join(tree, config.FileName), tc.edit(intakeConfig))
			_, _, skip := readDrainConfig(context.Background(), rec, tree, drainTestPolicy())
			wantDrainSkip(t, skip, tc.reason)
			if !strings.Contains(skip.Err.Error(), tc.detail) {
				t.Fatalf("skip = %v, want the refusal %q", skip, tc.detail)
			}
		})
	}
}

func TestReadDrainConfigAcceptsTheRecordedProfile(t *testing.T) {
	f := newIntakeFixture(t, nil)
	rec := f.recorded(t, IntakeRequest{Fresh: true})
	tree := drainTree(t, rec)
	dc, estimate, skip := readDrainConfig(context.Background(), rec, tree, drainTestPolicy())
	if skip != nil {
		t.Fatalf("skip = %v", skip)
	}
	top, err := filepath.EvalSymlinks(tree)
	if err != nil {
		t.Fatal(err)
	}
	if dc.opts.Root != top || dc.opts.ProfileName != "full" || !dc.opts.Fresh || dc.class != "heavy" || dc.cores != resourceadmission.QueueCoreShare() {
		t.Fatalf("drain config = %+v", dc)
	}
	if estimate == nil || estimate.Class != "heavy" || estimate.Timeout != "1m" || estimate.WaitTimeout != "10s" {
		t.Fatalf("estimate = %+v", estimate)
	}
}

func TestReadDrainConfigCarriesStandardEvidenceIntoReceipt(t *testing.T) {
	t.Parallel()
	const standardConfig = `ci:
  contract: standard
  dev:
    timeout: 1m
    steps:
      - name: unit
        run: "true"
  commit:
    timeout: 1m
    steps:
      - name: unit
        run: "true"
  integrate:
    timeout: 1m
    steps:
      - name: unit
        run: "true"
  full:
    timeout: 1m
    admission:
      class: heavy
      priority: normal
      wait_timeout: 10s
    steps:
      - name: unit
        run: "true"
`
	f := newIntakeFixture(t, map[string]string{config.FileName: standardConfig})
	rec := f.recorded(t, IntakeRequest{})
	tree := drainTree(t, rec)
	dc, _, skip := readDrainConfig(context.Background(), rec, tree, drainTestPolicy())
	if skip != nil {
		t.Fatalf("read standard drain config: %v", skip)
	}
	if dc.opts.Contract != config.StandardCIContract || dc.opts.Entrypoint != "full" || dc.opts.Scope != "full" {
		t.Fatalf("drain options omit standard evidence metadata: %+v", dc.opts)
	}

	report := Report{ID: strings.Repeat("f", 32), Status: "succeeded", Steps: []StepReport{{Name: "unit", Status: "succeeded"}}}
	applyCIContractEvidence(&report, dc.opts)
	completeCIContractEvidence(&report)
	state := t.TempDir()
	if err := writeReport(state, report); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(state, report.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var got Report
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Contract != config.StandardCIContract || got.ContractRevision != config.StandardCIContractRevision || got.Entrypoint != "full" || got.Scope != "full" || got.Satisfied == nil || !*got.Satisfied {
		t.Fatalf("queued standard receipt lost evidence: %s", data)
	}
}

// An ancestor dva.yml found in place of the recorded one is config_drift.
func TestReadDrainConfigAncestorConfigIsDrift(t *testing.T) {
	t.Parallel()
	sub := filepath.Join("sub", config.FileName)
	f := newIntakeFixture(t, map[string]string{sub: intakeConfig})
	rec := f.recorded(t, IntakeRequest{Dir: filepath.Join(f.root, "sub")})
	tree := drainTree(t, rec)
	if err := os.Remove(filepath.Join(tree, sub)); err != nil {
		t.Fatal(err)
	}
	_, _, skip := readDrainConfig(context.Background(), rec, tree, drainTestPolicy())
	wantDrainSkip(t, skip, ReasonConfigDrift)
}

// An ancestor dva.yml outside the work tree is config_drift before anything
// reads it: neither a file that does not load (config_error) nor a profile
// without admission and with a host_slot step (admission_required) nor a file
// outside the head (config_outside_head) wins.
func TestReadDrainConfigAncestorOutsideTheTreeIsDriftFirst(t *testing.T) {
	t.Parallel()
	admission := "      admission:\n        class: heavy\n        priority: normal\n        wait_timeout: 10s\n"
	for name, content := range map[string]string{
		"does not load": "ci: [unclosed\n",
		"no admission and host_slot": strings.Replace(strings.Replace(intakeConfig, admission, "", 1),
			"          run: \"true\"\n", "          run: \"true\"\n          host_slot: true\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			f := newIntakeFixture(t, nil)
			rec := f.recorded(t, IntakeRequest{})
			tree := drainTree(t, rec)
			if err := os.Remove(filepath.Join(tree, config.FileName)); err != nil {
				t.Fatal(err)
			}
			writeIntakeFile(t, filepath.Join(filepath.Dir(tree), config.FileName), content)
			_, estimate, skip := readDrainConfig(context.Background(), rec, tree, drainTestPolicy())
			wantDrainSkip(t, skip, ReasonConfigDrift)
			if estimate != nil {
				t.Fatalf("a drifted config must not give an estimate: %+v", estimate)
			}
		})
	}
}

func TestReadDrainConfigSubmodulesAreSkipped(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, map[string]string{".gitmodules": "[submodule \"x\"]\n\tpath = x\n\turl = ./x\n"})
	rec := f.recorded(t, IntakeRequest{})
	_, _, skip := readDrainConfig(context.Background(), rec, drainTree(t, rec), drainTestPolicy())
	wantDrainSkip(t, skip, ReasonSubmodules)
}

func TestReadDrainConfigEnvFileDrift(t *testing.T) {
	t.Parallel()
	optional := strings.Replace(intakeConfig, "ci:\n", "env_file:\n  - {path: .env}\nci:\n", 1)
	f := newIntakeFixture(t, map[string]string{config.FileName: optional, ".gitignore": ".env\n"})
	writeIntakeFile(t, filepath.Join(f.root, ".env"), "TOKEN=one\n")
	rec := f.recorded(t, IntakeRequest{})
	tree := drainTree(t, rec)
	if _, _, skip := readDrainConfig(context.Background(), rec, tree, drainTestPolicy()); skip != nil {
		t.Fatalf("unchanged env file: skip = %v", skip)
	}
	writeIntakeFile(t, filepath.Join(f.root, ".env"), "TOKEN=two\n")
	_, _, skip := readDrainConfig(context.Background(), rec, tree, drainTestPolicy())
	wantDrainSkip(t, skip, ReasonEnvFileDrift)
}

// drainEnvStates measures the env files of the tree's config again at the
// requester's location, the list the drain keys with.
func drainEnvStates(t *testing.T, rec QueueRequestRecord, tree string) []EnvFileState {
	t.Helper()
	top, err := filepath.EvalSymlinks(tree)
	if err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(filepath.Join(top, filepath.FromSlash(rec.RelPath)), config.ForCI())
	if err != nil {
		t.Fatal(err)
	}
	files, _, err := inspectEnvFilesAt(c, requesterConfigDir(rec), rec.Top)
	if err != nil {
		t.Fatal(err)
	}
	var states []EnvFileState
	for _, f := range files {
		states = append(states, EnvFileState{Location: f.Location, Present: f.Present, Digest: f.Digest})
	}
	return states
}

// joinCase is a synchronous leader that ran rec's key from the requester's
// tree and left a done flight record, and the drain's view of the request
// from its own work tree.
type joinCase struct {
	rec    QueueRequestRecord
	tree   string
	dc     drainConfig
	flight *os.File
}

func newJoinCase(t *testing.T, f intakeFixture) joinCase {
	t.Helper()
	rec := f.recorded(t, IntakeRequest{})
	tree := drainTree(t, rec)
	dc, _, skip := readDrainConfig(context.Background(), rec, tree, drainTestPolicy())
	if skip != nil {
		t.Fatalf("skip = %v", skip)
	}
	outside := t.TempDir()
	state := filepath.Join(outside, "state")
	policy := filepath.Join(outside, "policy.json")
	writeIntakeFile(t, policy, drainTestPolicyJSON)
	leaderOpts := dc.opts
	leaderOpts.Root = rec.Root
	leaderOpts.StateDir, leaderOpts.lockDirectory, leaderOpts.resourceDirectory = state, state, filepath.Join(outside, "resource")
	leaderOpts.Env = append(hostEnvironment(), "DVA_RESOURCE_POLICY="+policy)
	leader, err := Run(context.Background(), leaderOpts)
	if err != nil || leader.Status != "succeeded" {
		t.Fatalf("leader: %+v %v", leader, err)
	}
	flight, err := tryFlight(state, rec.Key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { releaseLock(flight) })
	profile, err := resolvedProfileDigest(dc.opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFlight(flight, flightRecord{State: "done", Receipt: filepath.Join(state, leader.ID+".json"), Profile: profile}); err != nil {
		t.Fatal(err)
	}
	return joinCase{rec: rec, tree: tree, dc: dc, flight: flight}
}

// join is the drain's join decision: its own tree as root, the request time
// as arrival, and the key from the record with the env files measured again.
func (c joinCase) join(t *testing.T) bool {
	t.Helper()
	root, err := canonicalPath(c.dc.opts.Root)
	if err != nil {
		t.Fatal(err)
	}
	if requester, _ := canonicalPath(c.rec.Root); requester == root {
		t.Fatalf("the drain root %s is the requester's root", root)
	}
	profile, err := resolvedProfileDigest(c.dc.opts)
	if err != nil {
		t.Fatal(err)
	}
	_, ok, err := joinFlight(context.Background(), c.flight, root, c.dc.opts, profile, c.rec.RequestedAt, drainRekey(c.rec, drainEnvStates(t, c.rec, c.tree)), c.rec.Key)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

const joinEnvConfig = "env_file:\n  - {path: .env}\n"

// The drain joins a leader's done record when the env file in the
// requester's tree still has the content the request measured.
func TestDrainJoinsALeaderWithTheSameEnvFile(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, map[string]string{config.FileName: joinEnvConfig + intakeConfig, ".gitignore": ".env\n"})
	writeIntakeFile(t, filepath.Join(f.root, ".env"), "A=1\n")
	if c := newJoinCase(t, f); !c.join(t) {
		t.Fatal("an unchanged request did not join")
	}
}

// A changed env file is another key: no join, and the head check skips it.
func TestDrainDoesNotJoinAfterTheEnvFileChanged(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, map[string]string{config.FileName: joinEnvConfig + intakeConfig, ".gitignore": ".env\n"})
	writeIntakeFile(t, filepath.Join(f.root, ".env"), "A=1\n")
	c := newJoinCase(t, f)
	writeIntakeFile(t, filepath.Join(f.root, ".env"), "A=2\n")
	if c.join(t) {
		t.Fatal("joined after the env_file changed")
	}
	_, _, skip := readDrainConfig(context.Background(), c.rec, c.tree, drainTestPolicy())
	wantDrainSkip(t, skip, ReasonEnvFileDrift)
}

// A committed config link inside the head is neither config_drift nor a
// different key: the drain joins through it.
func TestDrainJoinsThroughACommittedConfigLink(t *testing.T) {
	t.Parallel()
	f := newIntakeFixture(t, map[string]string{filepath.Join("ci", "real.yml"): intakeConfig})
	link := filepath.Join(f.root, config.FileName)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("ci", "real.yml"), link); err != nil {
		t.Fatal(err)
	}
	commitIntakeFixture(t, f.root, "link the config")
	if c := newJoinCase(t, f); !c.join(t) {
		t.Fatal("a request through a committed config link did not join")
	}
}
