package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

type resourceCleanupKey struct{}
type resourceCleanupProbeKey struct{}
type resourceCleanupTracker struct {
	origin    resourceadmission.Origin
	workerCap int
	mu        sync.Mutex
	uncertain bool
	// lease receives each started process group so a quarantined claim can
	// later be proven ended without an operator.
	lease *resourceadmission.Lease
}

// launchFailedError is a failure before the process started: the launch
// record on the lease (BeginLaunch) or the start itself. Its text and chain
// are the wrapped error's, so receipts and callers read what they did
// before; a step whose error carries it is marked launch_failed.
type launchFailedError struct{ err error }

func (e *launchFailedError) Error() string { return e.err.Error() }
func (e *launchFailedError) Unwrap() error { return e.err }

// startResourceProcess starts cmd and records its process group on the
// lease. The launch is announced on the claim before Start, so a supervisor
// crash between Start and the record leaves the claim unprovable instead of
// looking ended. A failed record keeps that announcement and marks the
// tracker uncertain, so the lease is quarantined at the end.
func startResourceProcess(ctx context.Context, cmd *exec.Cmd) error {
	tracker, ok := ctx.Value(resourceCleanupKey{}).(*resourceCleanupTracker)
	if !ok || tracker.lease == nil {
		if err := startProcess(cmd); err != nil {
			return &launchFailedError{err: err}
		}
		return nil
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err := tracker.lease.BeginLaunch(recordCtx); err != nil {
		return &launchFailedError{err: fmt.Errorf("record process launch on resource lease: %w", err)}
	}
	if err := startProcess(cmd); err != nil {
		endCtx, endCancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer endCancel()
		return &launchFailedError{err: errors.Join(err, tracker.lease.EndLaunch(endCtx))}
	}
	if err := tracker.lease.TrackProcessGroup(recordCtx, cmd.Process.Pid); err != nil {
		tracker.mu.Lock()
		tracker.uncertain = true
		tracker.mu.Unlock()
	}
	return nil
}

func observeResourceCleanup(ctx context.Context, pid int) {
	tracker, ok := ctx.Value(resourceCleanupKey{}).(*resourceCleanupTracker)
	if !ok {
		return
	}
	probe := resourceProcessGroupGone
	if testProbe, ok := ctx.Value(resourceCleanupProbeKey{}).(func(int) bool); ok {
		probe = testProbe
	}
	if !confirmResourceGroupExit(pid, probe) {
		tracker.mu.Lock()
		tracker.uncertain = true
		tracker.mu.Unlock()
	}
}

// The final group sweep can return before the kernel has reaped every
// descendant. Only observe the original group here, never signal it again.
// The step context may already have expired. Bound this cleanup independently
// and require positive evidence of disappearance even at the deadline.
func confirmResourceGroupExit(pid int, gone func(int) bool) bool {
	const grace = 250 * time.Millisecond
	deadline := time.Now().Add(grace)
	for !gone(pid) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return false
		}
		time.Sleep(min(10*time.Millisecond, remaining))
	}
	return true
}

func (t *resourceCleanupTracker) isUncertain() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.uncertain
}

func ResourceOrigin(root, profile, route string) resourceadmission.Origin {
	repo := ""
	if root != "" {
		repo = filepath.Base(filepath.Clean(root))
	}
	return resourceadmission.Origin{Repository: repo, Profile: profile, Actor: submissionOrigin(os.Getenv).Runtime, Route: route}
}

func waitResourceProcess(ctx context.Context, cmd *exec.Cmd, started time.Time, step string, probe ...resourceadmission.NodeProbe) error {
	if tracker, ok := ctx.Value(resourceCleanupKey{}).(*resourceCleanupTracker); ok && tracker != nil {
		limit, _ := strconv.Atoi(environmentValue(cmd.Env, "DVA_RESOURCE_WORKER_LIMIT"))
		if tracker.workerCap > 0 && (limit < 1 || tracker.workerCap < limit) {
			limit = tracker.workerCap
		}
		return tracker.lease.WaitCommand(cmd, started, tracker.origin, limit, step, probe...)
	}
	return cmd.Wait()
}
