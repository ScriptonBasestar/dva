//go:build darwin || linux

package cirun

import (
	"context"
	"io"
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
