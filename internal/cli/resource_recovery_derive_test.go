//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// The operator never has to look up a digest, fingerprint or evidence file:
// the listing names the claim and the exact command, and a plan derives the rest.
func TestResourceRecoverDerivesEveryValue(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	policyPath := filepath.Join(dir, "policy")
	if err := os.WriteFile(policyPath, []byte(`{"capacity":2,"max_running":2,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"1m"}`), 0600); err != nil {
		t.Fatal(err)
	}
	_, fingerprint, err := resourceadmission.ReadPolicy(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("b", 32)
	claim, _ := json.Marshal(map[string]any{"ID": id, "Policy": fingerprint, "WorkerLimits": map[string]int{}, "Class": "heavy", "Priority": "normal", "State": "running", "QueuedAt": "2026-11-18T00:00:00Z"})
	for name, data := range map[string][]byte{id + ".json": claim, id + ".lock": nil, "state.lock": nil} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	old := resourceStateDirectory
	resourceStateDirectory = func() (string, error) { return dir, nil }
	defer func() { resourceStateDirectory = old }()
	oldTTY := bridgeOpenTTY
	bridgeOpenTTY = func() (*os.File, error) { return nil, os.ErrNotExist }
	defer func() { bridgeOpenTTY = oldTTY }()

	run := func(args ...string) (string, error) {
		cmd := newResourceRecoverCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(append([]string{"--policy", policyPath}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	listing, err := run()
	if err != nil {
		t.Fatal(err)
	}
	var candidates []recoveryCandidate
	if err := json.Unmarshal([]byte(listing), &candidates); err != nil || len(candidates) != 1 {
		t.Fatalf("listing: %s %v", listing, err)
	}
	c := candidates[0]
	if c.ClaimID != id || !c.Liveness.NeedsOperator || strings.Contains(c.Next, "<") || !strings.Contains(c.Next, "--claim-id "+id+" --apply") {
		t.Fatalf("candidate: %+v", c)
	}
	plan, err := run("--claim-id", id)
	if err != nil || !strings.Contains(plan, `"applied":false`) {
		t.Fatalf("derived plan: %s %v", plan, err)
	}
	if _, err := run("--claim-id", id, "--apply"); err == nil {
		t.Fatal("legacy claim released without a human terminal confirmation")
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json")); err != nil {
		t.Fatalf("claim removed: %v", err)
	}
	leftovers, _ := filepath.Glob(filepath.Join(os.TempDir(), "dva-recovery-*", "evidence.json"))
	for _, l := range leftovers {
		if b, _ := os.ReadFile(l); strings.Contains(string(b), id) {
			t.Fatalf("generated evidence left behind: %s", l)
		}
	}
	// Same unlocked claim and same valid preview as above, changing only the
	// worker cap. Listing remains possible but the preview must reject it.
	policy, _, err := resourceadmission.ReadPolicy(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	policy.WorkerLimits = map[string]int{"heavy": 2}
	updated, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policyPath, updated, 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := run(); err != nil || !strings.Contains(got, fingerprint) {
		t.Fatalf("compatible listing: %s %v", got, err)
	}
	if _, err := run("--claim-id", id); err == nil || !strings.Contains(err.Error(), "claim is not the expected running claim and policy") {
		t.Fatalf("wrong policy preview: %v", err)
	}
}

func TestResourceRecoveryRepeatDoesNotPrompt(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "policy")
	if err := os.WriteFile(path, []byte(`{"capacity":2,"max_running":2,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"1m"}`), 0600); err != nil {
		t.Fatal(err)
	}
	policy, fp, err := resourceadmission.ReadPolicy(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lease, err := resourceadmission.Acquire(ctx, dir, policy, fp, "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	id := lease.ID()
	if err := lease.Quarantine(); err != nil {
		t.Fatal(err)
	}
	digest, err := resourceadmission.ClaimDigest(dir, id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := resourceadmission.MachineEvidence(id, digest, fp, "fixture with no child process")
	if err != nil {
		t.Fatal(err)
	}
	evidence := filepath.Join(dir, "evidence")
	if err := os.WriteFile(evidence, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := resourceadmission.Recover(ctx, dir, id, digest, fp, path, evidence, true); err != nil {
		t.Fatal(err)
	}
	oldDir, oldTTY := resourceStateDirectory, bridgeOpenTTY
	t.Cleanup(func() { resourceStateDirectory, bridgeOpenTTY = oldDir, oldTTY })
	resourceStateDirectory = func() (string, error) { return dir, nil }
	bridgeOpenTTY = func() (*os.File, error) {
		t.Fatal("repeat reached terminal confirmation")
		return nil, os.ErrNotExist
	}
	for _, extra := range [][]string{nil, {"--apply"}, {"--claim-sha256", digest, "--apply"}} {
		cmd := newResourceRecoverCommand()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(append([]string{"--policy", path, "--claim-id", id}, extra...))
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), id+" already released") {
			t.Fatalf("repeat %v: %v", extra, err)
		}
	}
}

// Listing must see through a live worker-cap transition without turning
// compatibility into authorization to release the other policy's claim.
func TestResourceRecoveryWorkerPolicy(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	old := resourceStateDirectory
	resourceStateDirectory = func() (string, error) { return dir, nil }
	t.Cleanup(func() { resourceStateDirectory = old })
	path := filepath.Join(dir, "policy")
	writePolicy := func(capacity, limit int) (resourceadmission.Policy, string) {
		t.Helper()
		data := fmt.Sprintf(`{"capacity":%d,"max_running":2,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"1m","worker_limits":{"heavy":%d}}`, capacity, limit)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		p, fp, err := resourceadmission.ReadPolicy(path)
		if err != nil {
			t.Fatal(err)
		}
		return p, fp
	}
	run := func(args ...string) (string, error) {
		cmd := newResourceRecoverCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(append([]string{"--policy", path}, args...))
		err := cmd.Execute()
		return out.String(), err
	}
	p, original := writePolicy(2, 4)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lease, err := resourceadmission.Acquire(ctx, dir, p, original, "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	writePolicy(2, 2)
	if got, err := run(); err != nil || strings.TrimSpace(got) != "[]" {
		t.Fatalf("live: %q %v", got, err)
	}
	if err := lease.Quarantine(); err != nil {
		t.Fatal(err)
	}
	listing, err := run()
	var rows []recoveryCandidate
	if err != nil || json.Unmarshal([]byte(listing), &rows) != nil || len(rows) != 1 ||
		rows[0].ClaimID != lease.ID() || rows[0].RequiredPolicy != original || strings.Contains(rows[0].Next, "--apply") {
		t.Fatalf("quarantined: %s %v", listing, err)
	}
	writePolicy(3, 2)
	if _, err := run(); !errors.Is(err, resourceadmission.ErrPolicyMismatch) {
		t.Fatalf("capacity change: %v", err)
	}
}
