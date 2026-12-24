//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/federation"
)

func TestSharedKeySeparatesVerificationInputs(t *testing.T) {
	k := RequestKey{CommonDir: "/machine/a", RelPath: ".", Profile: "full", Head: strings.Repeat("1", 40), ConfigPath: "dva.yml"}
	o := Options{Entrypoint: "full", Scope: "full", Contract: config.StandardCIContract}
	key := func(k RequestKey, scope, input, profile string, prepare bool) string {
		t.Helper()
		digest, err := sharedKey(k, scope, input, profile, o, prepare)
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	want := key(k, "trusted", "files", "steps", false)
	k.CommonDir = "/machine/b"
	if got := key(k, "trusted", "files", "steps", false); got != want {
		t.Fatal("machine-local path changed identity")
	}
	for _, got := range []string{key(k, "untrusted", "files", "steps", false), key(k, "trusted", "other", "steps", false), key(k, "trusted", "files", "other", false), key(k, "trusted", "files", "steps", true)} {
		if got == want {
			t.Fatal("different verification shared a key")
		}
	}
	k.Base = strings.Repeat("2", 40)
	if key(k, "trusted", "files", "steps", false) == want {
		t.Fatal("base omitted")
	}
}

func TestFederationReceiptBindsLocalRequestAndRejectsDrift(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	fx := newIntakeFixture(t, map[string]string{"dva.yml": intakeConfig})
	a, err := fingerprint(ctx, fx.root)
	if err != nil {
		t.Fatal(err)
	}
	a.After = a.Before
	f := &federationRun{input: a}
	o := Options{Root: fx.root, StateDir: t.TempDir(), ProfileName: "full", Contract: config.StandardCIContract, Entrypoint: "full", Scope: "full", Request: &RequestObservation{ID: "local", Head: a.Commit, Root: fx.root, Attempt: 1}}
	now := time.Now()
	pass := true
	r := Report{ID: strings.Repeat("a", 32), Status: "succeeded", Attestation: a, Contract: o.Contract, Scope: "full", Satisfied: &pass, StartedAt: now, FinishedAt: now.Add(time.Second), LogPath: "private-log", Steps: []StepReport{{Name: "unit", Status: "succeeded", Workdir: "private-dir"}}}
	outcome, b, err := evidenceFor(r, a)
	if err != nil || outcome != "pass" || bytes.Contains(b, []byte("private-")) {
		t.Fatalf("unsafe evidence: %s %v", b, err)
	}
	l := &federation.Lease{State: outcome, Payload: b}
	joined, err := f.receive(ctx, o, l)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(o.StateDir, joined.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored Report
	if err = json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	rec := QueueRequestRecord{ID: "local", Head: a.Commit, Root: fx.root, Profile: "full", Attempts: 1, State: RequestPass}
	if stored.SharedRun != r.ID || !matchesResult(rec, stored) || standardEvidence(rec, stored) == nil {
		t.Fatal("lost request binding or standard evidence")
	}
	l.State = "fail"
	if got, err := f.receive(ctx, o, l); err == nil || got.ID != "" {
		t.Fatal("accepted contradictory verdict")
	}
	r.Steps[0].Status = "failed"
	r.Status = "failed"
	l.State, l.Payload, err = evidenceFor(r, a)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.receive(ctx, o, l); err == nil || got.Status != "failed" || got.ID == "" {
		t.Fatal("shared failure did not propagate")
	}
	writeIntakeFile(t, filepath.Join(fx.root, "changed"), "drift")
	if got, err := f.receive(ctx, o, l); err == nil || got.ID != "" {
		t.Fatal("joined after checkout changed")
	}
}

func TestFederationLegacyFullScopeAndWorkerGeneration(t *testing.T) {
	k := RequestKey{Head: strings.Repeat("a", 40), Profile: "unit", ConfigPath: "dva.yml", RelPath: "."}
	direct, err := sharedKey(k, "scope", "inputs", "profile", Options{Scope: "full", Entrypoint: "unit"}, false)
	if err != nil {
		t.Fatal(err)
	}
	queued, err := sharedKey(k, "scope", "inputs", "profile", Options{Entrypoint: "unit"}, false)
	if err != nil || queued != direct {
		t.Fatalf("legacy direct and drain scopes differ: %s %s %v", direct, queued, err)
	}
	r := QueueRequestRecord{FederationScope: "scope", ExpectedKey: direct, ExpectedGeneration: 1}
	old := r.localFederationKey()
	r.ExpectedGeneration++
	if old == r.localFederationKey() {
		t.Fatal("operator retry reused a stale worker request")
	}
}

func TestFederatedIntakeRechecksTerminalRecord(t *testing.T) {
	fx := newIntakeFixture(t, map[string]string{"dva.yml": intakeConfig})
	rec, refusal, err := prepareQueueRequest(t.Context(), IntakeRequest{Dir: fx.root, Profile: "full"}, nil)
	if err != nil || refusal != nil {
		t.Fatalf("prepare: %v %v", err, refusal)
	}
	rec.FederationScope = "shared"
	first, err := fx.store.submitObserved(rec, false, QueueSubmission{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fx.store.recordResult(first.Record.ID, drainResult{State: RequestPass, Counted: true}, 1, time.Now()); err != nil {
		t.Fatal(err)
	}
	next, err := fx.store.submitObserved(rec, false, QueueSubmission{})
	if err != nil || next.Record.ID == first.Record.ID || next.Record.State != RequestPending {
		t.Fatalf("returned old success: %v %v", next, err)
	}
	joined, err := fx.store.submitObserved(rec, false, QueueSubmission{})
	if err != nil || joined.Record.ID != next.Record.ID {
		t.Fatal("live shared request did not deduplicate")
	}
}

func TestFederationPinsBaseAndIgnoredEnvironment(t *testing.T) {
	fx := newIntakeFixture(t, map[string]string{"dva.yml": intakeConfig, ".gitignore": ".env\n"})
	path := filepath.Join(fx.root, ".env")
	writeIntakeFile(t, path, "FEATURE=one")
	measured, err := measureEnvFile(fx.root, path, true)
	if err != nil {
		t.Fatal(err)
	}
	report := config.InspectEnvFiles(".env", fx.root, nil)
	if len(report.Entries) != 1 || report.Entries[0].ParsedDigest() != measured.Digest {
		t.Fatal("parsed identity does not match the measured bytes")
	}
	source := KeySource{EnvFiles: []EnvFileLocation{{Path: path, Present: true, ParsedDigest: report.Entries[0].ParsedDigest()}}}
	k := RequestKey{EnvFiles: []EnvFileState{measured}}
	o := Options{Root: fx.root, Env: []string{"DVA_BASE=HEAD"}}
	if _, err = pinFederatedInputs(t.Context(), o, &source, nil, &k); err == nil {
		t.Fatal("accepted mutable comparison ref")
	}
	base := headOf(t, fx.root)
	o.Env = []string{"DVA_BASE=" + base}
	if _, err = pinFederatedInputs(t.Context(), o, nil, &QueueRequestRecord{}, &k); err == nil {
		t.Fatal("unkeyed inherited base")
	}
	snap, err := pinFederatedInputs(t.Context(), o, &source, nil, &k)
	if err != nil || k.Base != base {
		t.Fatalf("base not pinned: %v", err)
	}
	writeIntakeFile(t, path, "FEATURE=two")
	replacement, err := measureEnvFile(fx.root, path, true)
	if err != nil {
		t.Fatal(err)
	}
	changed := RequestKey{EnvFiles: []EnvFileState{replacement}}
	if _, err := pinFederatedInputs(t.Context(), o, &source, nil, &changed); err == nil {
		t.Fatal("accepted replacement between parsing and key generation")
	}
	if snap.check() == nil {
		t.Fatal("ignored environment drift accepted")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if snap.check() == nil {
		t.Fatal("removed environment accepted")
	}
}

func TestFederationRefusesUnprovenStepAndSiblingInputs(t *testing.T) {
	t.Setenv("DVA_BASE", "")
	fx := newIntakeFixture(t, map[string]string{"dva.yml": intakeConfig})
	o := Options{Root: fx.root, Profile: config.CIProfile{Steps: []config.CIStep{{Name: "unit", Environment: map[string]string{"DVA_BASE": "origin/develop"}}}}}
	if _, err := pinFederatedInputs(t.Context(), o, &KeySource{}, nil, &RequestKey{}); err == nil || !strings.Contains(err.Error(), "step-level") {
		t.Fatalf("step ref accepted: %v", err)
	}
	o.Profile.Steps[0].Environment = nil
	writeIntakeFile(t, filepath.Join(fx.root, inputLock), "{}")
	for _, rec := range []*QueueRequestRecord{nil, {Top: fx.root}} {
		if _, err := pinFederatedInputs(t.Context(), o, &KeySource{}, rec, &RequestKey{}); err == nil || !strings.Contains(err.Error(), "sibling") {
			t.Fatalf("unproven sibling accepted: %v", err)
		}
	}
}
