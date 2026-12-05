//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// removableFixture is drain directories whose claim directory holds real
// lease claims of the drain test policy.
type removableFixture struct {
	dirs       drainDirs
	policyPath string
	policy     resourceadmission.Policy
	digest     string
}

func newRemovableFixture(t *testing.T) removableFixture {
	t.Helper()
	f := removableFixture{dirs: newTestDrainDirs(t), policyPath: filepath.Join(t.TempDir(), "policy.json")}
	writeIntakeFile(t, f.policyPath, drainTestPolicyJSON)
	var err error
	if f.policy, f.digest, err = resourceadmission.ReadPolicy(f.policyPath); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestDrainRemovableCrashChild is the helper process crashedClaim runs: it
// takes a heavy lease and exits without completing it.
func TestDrainRemovableCrashChild(t *testing.T) {
	if os.Getenv("DVA_DRAIN_CRASH_CHILD") != "1" {
		t.Skip("helper process")
	}
	policy, digest, err := resourceadmission.ReadPolicy(os.Getenv("DVA_DRAIN_CRASH_POLICY"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lease, err := resourceadmission.Acquire(ctx, os.Getenv("DVA_DRAIN_CRASH_DIR"), policy, digest, "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = os.Stdout.WriteString("CLAIM=" + lease.ID() + "\n")
	os.Exit(0)
}

// crashedClaim leaves a running claim whose supervisor has exited: the
// machine verdict for it is Ended.
func (f removableFixture) crashedClaim(t *testing.T) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDrainRemovableCrashChild$")
	// The child sees no ambient DVA_* variable: only the three it reads.
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "DVA_") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "DVA_DRAIN_CRASH_CHILD=1", "DVA_DRAIN_CRASH_DIR="+f.dirs.Claims, "DVA_DRAIN_CRASH_POLICY="+f.policyPath)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("crash child: %s %v", out, err)
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if id, ok := strings.CutPrefix(line, "CLAIM="); ok {
			return id
		}
	}
	t.Fatalf("crash child printed no claim: %s", out)
	return ""
}

// recover releases a crashed claim the way `dva resource recover` does, with
// evidence written to a private file.
func (f removableFixture) recover(t *testing.T, id string, unknown bool) {
	t.Helper()
	digest, err := resourceadmission.ClaimDigest(f.dirs.Claims, id)
	if err != nil {
		t.Fatal(err)
	}
	var evidence any = resourceadmission.RecoveryEvidence{ClaimID: id, ClaimSHA256: digest, PolicyFingerprint: f.digest, WorkloadEnded: true, Explanation: "operator verified the workload ended"}
	if unknown {
		evidence = resourceadmission.UnknownRecoveryEvidence{ClaimID: id, ClaimSHA256: digest, PolicyFingerprint: f.digest, WorkloadState: "unknown", Decision: "release-accounting", AcceptOverlappingWorkload: true, AuthorizationRef: "test", Reason: "test"}
	}
	data, err := json.Marshal(evidence)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "evidence.json")
	writeIntakeFile(t, path, string(data))
	recoverFn := resourceadmission.Recover
	if unknown {
		recoverFn = resourceadmission.RecoverUnknown
	}
	if res, err := recoverFn(context.Background(), f.dirs.Claims, id, digest, f.digest, f.policyPath, path, true); err != nil || !res.Applied {
		t.Fatalf("recover: %+v %v", res, err)
	}
}

func (f removableFixture) receipt(id string) string {
	return filepath.Join(f.dirs.Claims, id+".recovery-receipt")
}

// writeReceipt writes a 0400 recovery receipt for a claim that is gone.
func (f removableFixture) writeReceipt(t *testing.T, id, data string) {
	t.Helper()
	writeIntakeFile(t, f.receipt(id), data)
	if err := os.Chmod(f.receipt(id), 0o400); err != nil {
		t.Fatal(err)
	}
}

// The tree of a pair file is removable exactly when nothing says its
// workload may still run («drain 한 번» 3): a live claim, a claim recovered
// with workload_state unknown and a receipt that cannot be read keep it; an
// Ended claim, a claim the sweep released, a claim an operator recovered as
// ended and a gone claim without a receipt free it.
func TestDrainRemovableFollowsTheClaimAndItsReceipt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		claim     func(t *testing.T, f removableFixture) string
		removable bool
		reason    string
	}{
		{name: "live claim", reason: "has not ended", claim: func(t *testing.T, f removableFixture) string {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			lease, err := resourceadmission.Acquire(ctx, f.dirs.Claims, f.policy, f.digest, "heavy", "normal")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = lease.Complete(context.Background()) })
			return lease.ID()
		}},
		{name: "Ended claim", removable: true, claim: func(t *testing.T, f removableFixture) string {
			id := f.crashedClaim(t)
			if live, err := resourceadmission.Liveness(f.dirs.Claims, id); err != nil || !live.Ended {
				t.Fatalf("crashed claim liveness = %+v %v, want Ended", live, err)
			}
			return id
		}},
		{name: "claim released by the sweep", removable: true, claim: func(t *testing.T, f removableFixture) string {
			id := f.crashedClaim(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			lease, err := resourceadmission.Acquire(ctx, f.dirs.Claims, f.policy, f.digest, "light", "normal")
			if err != nil {
				t.Fatal(err)
			}
			if err := lease.Complete(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(f.receipt(id)); err != nil {
				t.Fatalf("the sweep wrote no machine receipt: %v", err)
			}
			return id
		}},
		{name: "operator recover as ended", removable: true, claim: func(t *testing.T, f removableFixture) string {
			id := f.crashedClaim(t)
			f.recover(t, id, false)
			return id
		}},
		{name: "operator recover with workload_state unknown", reason: "workload_state unknown", claim: func(t *testing.T, f removableFixture) string {
			id := f.crashedClaim(t)
			f.recover(t, id, true)
			return id
		}},
		{name: "receipt of another schema", reason: "unknown schema", claim: func(t *testing.T, f removableFixture) string {
			id := strings.Repeat("c", 32)
			f.writeReceipt(t, id, `{"schema":"other/1","evidence_base64":"e30="}`)
			return id
		}},
		{name: "receipt over 64 KiB", reason: "too large", claim: func(t *testing.T, f removableFixture) string {
			id := strings.Repeat("d", 32)
			f.writeReceipt(t, id, `{"schema":"dva-resource-recovery/1","evidence_base64":"e30=","pad":"`+strings.Repeat("x", 64<<10)+`"}`)
			return id
		}},
		{name: "receipt without evidence", reason: "no evidence", claim: func(t *testing.T, f removableFixture) string {
			id := strings.Repeat("e", 32)
			f.writeReceipt(t, id, `{"schema":"dva-resource-recovery/1"}`)
			return id
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRemovableFixture(t)
			id := tc.claim(t, f)
			ok, reason := f.dirs.removable(pairFile{ClaimID: id, CommonDir: "/r/.git"})
			if ok != tc.removable || (!ok && !strings.Contains(reason, tc.reason)) {
				t.Fatalf("removable = %v %q, want %v with %q", ok, reason, tc.removable, tc.reason)
			}
		})
	}
}

// A retained tree survives cleanup with its pair file; a removable one is
// gone with it.
func TestDrainCleanupKeepsTheTreeAnUnknownRecoveryGuards(t *testing.T) {
	f := newRemovableFixture(t)
	kept, freed := "4444444444444444", "5555555555555555"
	unknownID, endedID := f.crashedClaim(t), ""
	f.recover(t, unknownID, true)
	endedID = f.crashedClaim(t)
	f.recover(t, endedID, false)
	for h, id := range map[string]string{kept: unknownID, freed: endedID} {
		if err := os.Mkdir(f.dirs.treePath(h), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := f.dirs.writePair(h, pairFile{ClaimID: id, CommonDir: filepath.Join(t.TempDir(), "gone")}); err != nil {
			t.Fatal(err)
		}
	}
	items, err := f.dirs.planCleanup()
	if err != nil {
		t.Fatal(err)
	}
	retained := f.dirs.applyCleanup(context.Background(), items)
	if len(retained) != 1 || retained[0].Path != f.dirs.treePath(kept) || !strings.Contains(retained[0].Reason, "workload_state unknown") {
		t.Fatalf("retained = %+v", retained)
	}
	for path, gone := range map[string]bool{f.dirs.treePath(kept): false, f.dirs.pairPath(kept): false, f.dirs.treePath(freed): true, f.dirs.pairPath(freed): true} {
		if _, err := os.Lstat(path); gone != errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: gone = %v, want %v", path, !gone, gone)
		}
	}
}
