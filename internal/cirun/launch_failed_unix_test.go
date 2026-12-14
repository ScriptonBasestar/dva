//go:build darwin || linux

package cirun

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// A step whose process cannot start is marked launch_failed and keeps the
// start error's own text; a step that started and exited non-zero is not.
// A step runs under /bin/sh, so a missing command is an exit status; a NUL
// in the environment is refused by Start itself.
func TestRunStepMarksALaunchFailure(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		ctx    context.Context
		step   config.CIStep
		launch bool
		text   string
	}{
		"start refused": {context.Background(), config.CIStep{Name: "start", Run: "true", Environment: map[string]string{"DVA_LAUNCH_PROBE": "a\x00b"}}, true, "exec: environment variable contains NUL"},
		// A closed lease refuses BeginLaunch before Start is tried.
		"launch record refused": {context.WithValue(context.Background(), resourceCleanupKey{}, &resourceCleanupTracker{lease: &resourceadmission.Lease{}}), config.CIStep{Name: "record", Run: "true"}, true, "record process launch on resource lease: resource lease already closed"},
		"exit status":           {context.Background(), config.CIStep{Name: "exit", Run: "exit 3"}, false, "exit status 3"},
	} {
		t.Run(name, func(t *testing.T) {
			r, err := runStep(tc.ctx, root, tc.step, nil, 1, "test", io.Discard, time.Now())
			if err == nil || err.Error() != tc.text || r.Error != tc.text {
				t.Fatalf("error = %v, receipt error %q, want %q", err, r.Error, tc.text)
			}
			if r.Status != "failed" || r.LaunchFailed != tc.launch {
				t.Fatalf("step = %+v", r)
			}
		})
	}
}

// The drain always holds a lease: its start goes BeginLaunch, a refused
// Start, then EndLaunch. That step is launch_failed with Start's own text,
// and the claim no longer announces a launch.
func TestRunStepMarksALaunchFailureUnderALease(t *testing.T) {
	root, _, resource, p, digest := bridgeFixture(t)
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	lease, err := resourceadmission.Acquire(ctx, resource, p, digest, "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Complete(context.Background()) }()
	tracker := &resourceCleanupTracker{lease: lease}
	step := config.CIStep{Name: "start", Run: "true", Environment: map[string]string{"DVA_LAUNCH_PROBE": "a\x00b"}}
	r, err := runStep(context.WithValue(ctx, resourceCleanupKey{}, tracker), root, step, nil, 1, "test", io.Discard, time.Now())
	const text = "exec: environment variable contains NUL"
	if err == nil || err.Error() != text || r.Error != text {
		t.Fatalf("error = %v, receipt error %q, want %q", err, r.Error, text)
	}
	if r.Status != "failed" || !r.LaunchFailed || tracker.isUncertain() {
		t.Fatalf("step = %+v, tracker uncertain %v", r, tracker.isUncertain())
	}
	data, err := os.ReadFile(filepath.Join(resource, lease.ID()+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var claim struct {
		ID        string
		Launching int
		PGIDs     []int
	}
	if err := json.Unmarshal(data, &claim); err != nil || claim.ID != lease.ID() {
		t.Fatalf("claim = %s, %v", data, err)
	}
	if claim.Launching != 0 || len(claim.PGIDs) != 0 {
		t.Fatalf("claim after a refused start = %+v, want no launch and no process group", claim)
	}
}

func TestUnverifiedNativeExitStillFails(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		run  string
		want int
	}{
		{"exit 3", 3}, {"exit 4", 4}, {"exit 1", 0}, {"exit 124", 0},
	} {
		step := config.CIStep{Name: "verify", Run: tc.run, UnverifiedExitCodes: []int{3, 4}}
		r, err := runStep(context.Background(), root, step, nil, 1, "test", io.Discard, time.Now())
		if err == nil || r.Status != "failed" || r.UnverifiedExitCode != tc.want {
			t.Fatalf("%s: %+v %v", tc.run, r, err)
		}
	}
}
