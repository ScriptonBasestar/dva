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
