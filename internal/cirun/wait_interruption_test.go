//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// The test process owns a temporary admission lease. Only its own child
// waits on that lease, and only that child is interrupted.
func TestInterruptedAdmissionOwner(t *testing.T) {
	const marker = "DVA_TEST_INTERRUPTED_OWNER"
	if os.Getenv(marker) == "child" {
		root, state, resource := os.Getenv("TEST_ROOT"), os.Getenv("TEST_STATE"), os.Getenv("TEST_RESOURCE")
		_, err := Run(context.Background(), Options{Root: root, StateDir: state, lockDirectory: state, resourceDirectory: resource, ProfileName: "full",
			Env:     []string{"DVA_RESOURCE_POLICY=" + filepath.Join(root, "policy.json")},
			Profile: config.CIProfile{Timeout: "1m", MaxParallel: 1, Admission: &config.CIAdmission{Class: "heavy", Priority: "normal", WaitTimeout: "45s"}, Steps: []config.CIStep{{Name: "never", Run: "true"}}}})
		t.Fatalf("unexpected admission completion: %v", err)
	}
	root, state, resource, p, digest := bridgeFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	held, err := resourceadmission.Acquire(ctx, resource, p, digest, "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Complete(context.Background()) }()
	childCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(childCtx, os.Args[0], "-test.run=^TestInterruptedAdmissionOwner$")
	cmd.Env = []string{marker + "=child", "TEST_ROOT=" + root, "TEST_STATE=" + state, "TEST_RESOURCE=" + resource, "PATH=" + os.Getenv("PATH"), "HOME=" + root}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case err := <-done:
			t.Fatalf("waiter exited early: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
		records, err := Status(state)
		if err != nil {
			t.Fatal(err)
		}
		if len(records) != 1 || records[0].Admission == nil || records[0].Admission.Liveness != "active" {
			continue
		}
		stop()
		if err := <-done; err == nil {
			t.Fatal("expected interrupted waiter")
		}
		after, err := Status(state)
		if err != nil || len(after) != 1 || after[0].ID != records[0].ID || after[0].Status != "stale" {
			t.Fatalf("after interruption: %+v %v", after, err)
		}
		return
	}
}
