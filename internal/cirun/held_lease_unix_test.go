//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// heldFixture is a host policy, private CI and resource state, and a queue
// lease the test holds the way the drain does (TASK-639 «HeldLease»).
type heldFixture struct {
	root, state, resource, policyPath, workers string
	policy                                     resourceadmission.Policy
	digest                                     string
}

func newHeldFixture(t *testing.T) heldFixture {
	t.Helper()
	idleDeviceFixture(t)
	t.Setenv("DVA_RESOURCE_SUPERVISED", "")
	t.Setenv("DVA_RESOURCE_POLICY", "")
	t.Setenv(parentRunEnv, "")
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	f := heldFixture{root: root, state: t.TempDir(), resource: filepath.Join(outside, "resource"), policyPath: filepath.Join(outside, "policy.json"), workers: filepath.Join(outside, "workers")}
	// worker_limits.heavy 4 is above the lease's one core, so a step sees
	// the queue worker total, not the class limit.
	data := `{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m","worker_limits":{"heavy":4,"light":1}}`
	if err := os.WriteFile(f.policyPath, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	f.policy, f.digest, err = resourceadmission.ReadPolicy(f.policyPath)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// lease takes a one-core heavy queue lease and completes it at cleanup.
func (f heldFixture) lease(t *testing.T) *resourceadmission.Lease {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lease, err := resourceadmission.AcquireShare(ctx, f.resource, f.policy, f.digest, "heavy", "background", resourceadmission.Share{Pool: resourceadmission.QueuePool, Cores: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		done, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = lease.Complete(done)
	})
	return lease
}

// options is an admission profile with one step that records the worker
// limit it was given.
func (f heldFixture) options(lease *resourceadmission.Lease) Options {
	opts := Options{Root: f.root, ProfileName: "full", StateDir: f.state, lockDirectory: f.state, resourceDirectory: f.resource,
		Env: append(hostEnvironment(), "DVA_RESOURCE_POLICY="+f.policyPath),
		Profile: config.CIProfile{Timeout: "10s", MaxParallel: 2, Admission: &config.CIAdmission{Class: "heavy", Priority: "normal", WaitTimeout: "1s"},
			Steps: []config.CIStep{{Name: "work", Run: `printf '%s' "$DVA_RESOURCE_WORKER_LIMIT" > '` + f.workers + `'`}}}}
	if lease != nil {
		opts.HeldLease = &HeldLease{Lease: lease, Class: "heavy", Cores: 1, Policy: f.policy}
		opts.Request = &RequestObservation{ID: "20261205T010203Z-0123abcd", Root: f.root, Head: strings.Repeat("a", 40), Attempt: 1}
	}
	return opts
}

func (f heldFixture) claims(t *testing.T) []resourceadmission.StatusEntry {
	t.Helper()
	entries, err := resourceadmission.Status(context.Background(), f.resource, f.digest)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func (f heldFixture) receipt(t *testing.T, id string) Report {
	t.Helper()
	receipts, err := Status(f.state)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range receipts {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("no receipt %s in %+v", id, receipts)
	return Report{}
}

// Run under a held lease takes no profile admission, bounds workers by the
// lease's cores, and records request and the held admission (card 639
// completion criteria on the queue lease and the HeldLease run).
func TestRunWithHeldLeaseSkipsAdmission(t *testing.T) {
	f := newHeldFixture(t)
	lease := f.lease(t)
	opts := f.options(lease)
	r, err := Run(context.Background(), opts)
	if err != nil || r.Status != "succeeded" {
		t.Fatalf("held run: status=%s err=%v", r.Status, err)
	}
	if claims := f.claims(t); len(claims) != 1 || claims[0].ID != lease.ID() || claims[0].State != "running" || claims[0].Pool != resourceadmission.QueuePool {
		t.Fatalf("claims = %+v, want only the held lease, still running", claims)
	}
	if len(r.Steps) != 1 || r.Steps[0].Admission != nil {
		t.Fatalf("step took its own admission: %+v", r.Steps)
	}
	workers, err := os.ReadFile(f.workers)
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprint(resourceadmission.QueueWorkerLimit(f.policy, "heavy", 1)); string(workers) != want || want != "1" {
		t.Fatalf("worker limit = %q, want the queue total %s", workers, want)
	}
	receipt := f.receipt(t, r.ID)
	if receipt.Request == nil || *receipt.Request != *opts.Request {
		t.Fatalf("receipt request = %+v, want %+v", receipt.Request, opts.Request)
	}
	if a := receipt.Admission; a == nil || a.Outcome != "held" || a.ClaimID != lease.ID() || a.Class != "heavy" {
		t.Fatalf("receipt admission = %+v", a)
	}
	if r.CleanupUncertain {
		t.Fatal("confirmed cleanup reported uncertain")
	}
}

// A held run refuses a host_slot step before it resolves any host_slot
// admission: the held lease is not a slot, and the drain never runs such a
// profile because admission and host_slot do not load together (ISSUE-626).
// The profile drops admission so the load refusal does not answer first and
// the held run's own guard is what the test reaches.
func TestRunWithHeldLeaseRefusesHostSlot(t *testing.T) {
	f := newHeldFixture(t)
	opts := f.options(f.lease(t))
	opts.Profile.Admission = nil
	opts.Profile.Steps[0].HostSlot = true
	if _, err := Run(context.Background(), opts); err == nil || !strings.Contains(err.Error(), `held resource lease cannot run host_slot step "work"`) {
		t.Fatalf("held host_slot run: %v", err)
	}
	if _, err := os.Stat(hostSlotPath(f.state)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the TASK-621 file slot was taken: %v", err)
	}
	if _, err := os.Stat(f.workers); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the step ran: %v", err)
	}
}

// A step whose process group the tracker cannot prove gone makes the held
// run's cleanup uncertain: the report says so to the drain, the receipt's
// admission says quarantined (CleanupUncertain is never written to a
// receipt), and Run leaves the lease to the drain, which quarantines it
// (card 639 completion criterion on the steps' process groups).
func TestRunWithHeldLeaseReportsUncertainCleanupFromTheTracker(t *testing.T) {
	f := newHeldFixture(t)
	lease := f.lease(t)
	ctx := context.WithValue(context.Background(), resourceCleanupProbeKey{}, func(int) bool { return false })
	r, _ := Run(ctx, f.options(lease))
	if !r.CleanupUncertain || r.Admission == nil || r.Admission.Outcome != "quarantined" {
		t.Fatalf("report = cleanup_uncertain %v admission %+v", r.CleanupUncertain, r.Admission)
	}
	receipt := f.receipt(t, r.ID)
	if receipt.Admission == nil || receipt.Admission.Outcome != "quarantined" || receipt.Admission.ClaimID != lease.ID() {
		t.Fatalf("receipt admission = %+v", receipt.Admission)
	}
	if claims := f.claims(t); len(claims) != 1 || claims[0].State != "running" {
		t.Fatalf("claims = %+v, want the held lease left to the drain", claims)
	}
	if err := lease.Quarantine(); err != nil {
		t.Fatal(err)
	}
	if claims := f.claims(t); len(claims) != 1 || claims[0].State != "quarantined" {
		t.Fatalf("claims after the drain's quarantine = %+v", claims)
	}
}

// The synchronous leader's own admission is a queue-pool lease with the
// profile's declared cores, and its workers are bounded by them
// (card 639 completion criterion on the queue lease, queue.go QueueShare).
func TestRunQueuedLeaderTakesAQueuePoolLease(t *testing.T) {
	f := newQueueFixture(t)
	workers := filepath.Join(t.TempDir(), "workers")
	cores := 1
	opts := f.options(`printf '%s' "$DVA_RESOURCE_WORKER_LIMIT" > '` + workers + `'; sleep 1`)
	opts.Profile.Admission.Cores = &cores
	_, digest, err := resourceadmission.ReadPolicy(f.policy)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan queuedResult, 1)
	go func() {
		r, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
		done <- queuedResult{r, err}
	}()
	var seen []resourceadmission.StatusEntry
	deadline := time.Now().Add(10 * time.Second)
	for len(seen) == 0 && time.Now().Before(deadline) {
		entries, _ := resourceadmission.Status(context.Background(), f.resource, digest)
		for _, e := range entries {
			if e.State == "running" {
				seen = append(seen, e)
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	res := <-done
	if res.err != nil || res.report.Status != "succeeded" {
		t.Fatalf("queued run: status=%s err=%v", res.report.Status, res.err)
	}
	if len(seen) != 1 || seen[0].Pool != resourceadmission.QueuePool || seen[0].Cores != 1 {
		t.Fatalf("running claims = %+v, want one queue-pool lease of 1 core", seen)
	}
	got, err := os.ReadFile(workers)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "1" {
		t.Fatalf("worker limit = %q, want the lease's 1 core, not worker_limits.heavy 4", got)
	}
}

// A leader whose declared cores exceed the queue share is refused with
// exceeds_queue_share before it waits: no lease, no step.
func TestRunQueuedLeaderLargerThanTheShareIsRefused(t *testing.T) {
	f := newQueueFixture(t)
	cores := resourceadmission.QueueCoreShare() + 1
	opts := f.options("true")
	opts.Profile.Admission.Cores = &cores
	_, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
	shareErr, ok := errors.AsType[*resourceadmission.QueueShareError](err)
	if !ok || shareErr.Limit != resourceadmission.QueueLimitCores || !strings.Contains(err.Error(), resourceadmission.ReasonExceedsQueueShare) {
		t.Fatalf("err = %v, want exceeds_queue_share on cores", err)
	}
	if n := f.executions(t); n != 0 {
		t.Fatalf("%d executions of a refused leader", n)
	}
	if _, err := os.Stat(f.resource); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused leader touched resource state: %v", err)
	}
}
