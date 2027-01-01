//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// Only the test's own child is killed. SIGKILL skips its deferred receipt
// write, so the lock released by the OS is the only evidence that it ended.
func TestInterruptedAdmissionOwner(t *testing.T) {
	const marker = "DVA_TEST_INTERRUPTED_OWNER"
	if phase := os.Getenv(marker); phase != "" {
		root, state, resource := os.Getenv("TEST_ROOT"), os.Getenv("TEST_STATE"), os.Getenv("TEST_RESOURCE")
		if phase == "device" {
			pressureProbe = func(context.Context) (string, bool) { return "busy", false }
		}
		_, err := Run(context.Background(), Options{Root: root, StateDir: state, lockDirectory: state, resourceDirectory: resource, ProfileName: "full",
			deviceManaged: phase == "device",
			Env:           []string{"DVA_RESOURCE_POLICY=" + filepath.Join(root, "policy.json")},
			Profile:       config.CIProfile{Timeout: "1m", MaxParallel: 1, Admission: &config.CIAdmission{Class: "heavy", Priority: "normal", WaitTimeout: "45s"}, Steps: []config.CIStep{{Name: "never", Run: "true"}}}})
		t.Fatalf("unexpected admission completion: %v", err)
	}
	t.Run("lease", func(t *testing.T) { interruptWaiter(t, marker, "lease", "") })
	// The receipt is active before the device wait starts, so the held message
	// is what proves that the child was killed during that wait.
	t.Run("device", func(t *testing.T) { interruptWaiter(t, marker, "device", "ci device held: busy") })
}

func interruptWaiter(t *testing.T, marker, phase, held string) {
	t.Helper()
	root, state, resource, p, digest := bridgeFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if phase == "lease" {
		lease, err := resourceadmission.Acquire(ctx, resource, p, digest, "heavy", "normal")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lease.Complete(context.Background()) }()
	}
	logPath := filepath.Join(t.TempDir(), "stderr")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	output := func() string {
		data, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	childCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestInterruptedAdmissionOwner$")
	cmd.Env = []string{marker + "=" + phase, "TEST_ROOT=" + root, "TEST_STATE=" + state, "TEST_RESOURCE=" + resource, "PATH=" + os.Getenv("PATH"), "HOME=" + root}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case err := <-done:
			t.Fatalf("waiter exited early: %v\n%s", err, output())
		case <-ctx.Done():
			t.Fatalf("waiter did not reach the %s wait: %v\n%s", phase, ctx.Err(), output())
		case <-time.After(20 * time.Millisecond):
		}
		if !strings.Contains(output(), held) {
			continue
		}
		records, err := Status(state)
		if err != nil {
			t.Fatal(err)
		}
		if len(records) != 1 || records[0].Admission == nil || records[0].Admission.Liveness != "active" {
			continue
		}
		if records[0].Status != "waiting" {
			t.Fatalf("live waiter: %+v", records[0])
		}
		stop()
		if err := <-done; err == nil {
			t.Fatal("expected interrupted waiter")
		}
		after, err := Status(state)
		if err != nil || len(after) != 1 || after[0].ID != records[0].ID || after[0].Status != "stale" ||
			after[0].Error != "waiting receipt has no active lock" || after[0].Admission == nil || after[0].Admission.Liveness != "stale" {
			t.Fatalf("after interruption: %+v %v", after, err)
		}
		return
	}
}
