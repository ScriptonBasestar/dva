//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestReceiptStoreSelection(t *testing.T) {
	t.Setenv(FederationEnv, "")
	t.Setenv(ReceiptStoreEnv, "/operator/policy")
	for _, name := range []string{"dev", "commit", "integrate", "full", "release"} {
		o := Options{ProfileName: name, Entrypoint: name, Scope: "full", Contract: config.StandardCIContract}
		if UseReceiptStore(o) != (name == "full" || name == "integrate") {
			t.Fatal(name)
		}
		o.Fresh = true
		if UseReceiptStore(o) {
			t.Fatal("fresh")
		}
		o.Fresh = false
		o.Scope = "partial"
		if UseReceiptStore(o) {
			t.Fatal("partial")
		}
	}
	t.Setenv(FederationEnv, "/operator/coordinator")
	if storeProfile(config.StandardCIContract, "full", false, 0) {
		t.Fatal("mixed backends")
	}
}

func TestReceiptStoreRoundTrip(t *testing.T) {
	ctx := t.Context()
	t.Setenv(FederationEnv, "")
	t.Setenv("DVA_BASE", "")
	root := newIntakeFixture(t, nil).root
	const origin = "https://example.org/repo.git"
	if err := runGit(root, "remote", "add", "origin", origin); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "aws")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nif [ \"$3\" = - ]; then cat >object; else cat object; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "signer")
	writeIntakeFile(t, keyFile, base64.StdEncoding.EncodeToString(priv))
	policy := map[string]any{"repository": origin, "environment": "same", "policy": "v1", "target": "refs/heads/develop", "signing_key_file": keyFile, "trusted_public_keys": []string{base64.StdEncoding.EncodeToString(pub)}, "s3": map[string]string{"aws_cli": cli, "bucket": "ci-results", "endpoint": "https://storage.example.org"}}
	file := filepath.Join(dir, "policy")
	save := func() {
		b, err := json.Marshal(policy)
		if err != nil {
			t.Fatal(err)
		}
		writeIntakeFile(t, file, string(b))
	}
	save()
	t.Setenv(ReceiptStoreEnv, file)
	o := Options{Root: root, ProfileName: "full", Entrypoint: "full", Contract: config.StandardCIContract, Scope: "full", StateDir: t.TempDir(), Profile: config.CIProfile{Timeout: "1m", Steps: []config.CIStep{{Name: "unit", Run: "true"}}}}
	src := KeySource{ConfigFile: filepath.Join(root, "dva.yml")}
	f, err := prepareFederation(ctx, o, &src, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	originalHash := reuseEngineHash
	t.Cleanup(func() { reuseEngineHash = originalHash })
	reuseEngineHash = func() (string, error) { return strings.Repeat("b", 64), nil }
	other, err := prepareFederation(ctx, o, &src, nil, nil)
	if err != nil || other.key == f.key {
		t.Fatalf("binary change did not isolate receipt: %v", err)
	}
	reuseEngineHash = func() (string, error) { return "", os.ErrPermission }
	if _, err = queueStoreScope(root); err == nil {
		t.Fatal("unmeasurable binary accepted")
	}
	reuseEngineHash = originalHash
	if l, err := f.lookup(ctx, o); err != nil || l.State != "pending" {
		t.Fatalf("miss: %v %v", l, err)
	}
	a := f.input
	a.After = a.Before
	now := time.Now()
	r := Report{ID: strings.Repeat("a", 32), Status: "succeeded", Attestation: a, StartedAt: now.Add(-time.Second), FinishedAt: now, Steps: []StepReport{{Name: "unit", Status: "succeeded"}}}
	applyCIContractEvidence(&r, o)
	completeCIContractEvidence(&r)
	if _, err = f.run(ctx, o, func() (Report, error) { return r, nil }); err != nil {
		t.Fatal(err)
	}
	// Queue preparation is a separate execution graph and cannot pass by itself.
	queued := o
	prepare := "true"
	queued.Profile.QueuePrepare = &prepare
	queued.Request = &RequestObservation{ID: "queue", Head: a.Commit, Root: root, Attempt: 1}
	rec := QueueRequestRecord{Profile: "full", Head: a.Commit, Top: root, Root: root, RelPath: ".", KeyConfigPath: "dva.yml"}
	rec.FederationScope, err = queueStoreScope(root)
	if err != nil {
		t.Fatal(err)
	}
	q, err := prepareFederation(ctx, queued, nil, &rec, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l, err := q.lookup(ctx, queued); err != nil || l.State != "pending" {
		t.Fatalf("direct result reused for queue: %v %v", l, err)
	}
	qr := r
	qr.Steps = []StepReport{{Name: "queue-prepare", Status: "succeeded"}, r.Steps[0]}
	if _, err = q.run(ctx, queued, func() (Report, error) { return qr, nil }); err != nil {
		t.Fatal(err)
	}
	l, err := q.lookup(ctx, queued)
	if err != nil || l.State != "pass" {
		t.Fatalf("queue result not found: %v %v", l, err)
	}
	if joined, err := q.receive(ctx, queued, l); err != nil || joined.SharedRun != qr.ID {
		t.Fatalf("queue join: %v %v", joined, err)
	}
	for _, statuses := range [][2]string{{"skipped", "succeeded"}, {"succeeded", "skipped"}} {
		qr.Steps[0].Status, qr.Steps[1].Status = statuses[0], statuses[1]
		_, bad, err := evidenceFor(qr, a)
		if err != nil || validateStoredResult(bad, queued, now) == nil {
			t.Fatalf("bad prepare/check statuses: %v %v", statuses, err)
		}
	}
	if _, err = f.run(ctx, o, func() (Report, error) { return r, nil }); err != nil {
		t.Fatal(err)
	}
	delete(policy, "signing_key_file")
	save()
	got, err := RunFederated(ctx, o, src, nil)
	if err != nil || got.SharedRun != r.ID || got.Satisfied == nil || !*got.Satisfied {
		t.Fatalf("reader: %v %v", got, err)
	}
	_, payload, err := evidenceFor(r, a)
	if err != nil || validateStoredResult(payload, o, now.Add(25*time.Hour)) == nil {
		t.Fatal("expired result accepted")
	}
	writeIntakeFile(t, filepath.Join(dir, "object"), "corrupt")
	if l, err := f.lookup(ctx, o); err != nil || l.State != "pending" {
		t.Fatalf("corrupt: %v %v", l, err)
	}
}
