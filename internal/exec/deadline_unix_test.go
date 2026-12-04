//go:build darwin || linux || freebsd || netbsd || openbsd

package exec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// signalHelperEnv names the ready file of the SIGINT helper process; the
// helper test is skipped unless it is set.
const signalHelperEnv = "DVA_TEST_DEADLINE_SIGNAL_HELPER"

func TestRunTerminatesAtDeadlineAndReapsDescendants(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(500*time.Millisecond).UTC().Format(time.RFC3339Nano))
	pidFile := filepath.Join(t.TempDir(), "grandchild")
	started := time.Now()
	// stdout is a pipe (captured) that the background sleep holds open, so
	// without whole-group termination Wait would block for 30 seconds.
	_, err := captureSupervisedForTest(exec.Command("sh", "-c", `sleep 30 & echo $! > "$1"; sleep 30`, "sh", pidFile))
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("Run returned after %v; the deadline did not bound it", elapsed)
	}
	if !deadline.Binding(context.Background(), err) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error = %v, want DVA_DEADLINE binding", err)
	}
	if !strings.Contains(err.Error(), "binding limit") {
		t.Fatalf("error %q does not say DVA_DEADLINE was the binding limit", err)
	}
	waitGone(t, readPid(t, pidFile))
}

func TestSuperviseTreatsHeldPipeAfterSuccessAsSuccess(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	pidFile := filepath.Join(t.TempDir(), "grandchild")
	// The leader exits 0 while its background child still holds stdout, so
	// Wait reports exec.ErrWaitDelay; that is still a successful command.
	out, err := captureSupervisedForTest(exec.Command("sh", "-c", `sleep 30 & echo $! > "$1"; echo ok`, "sh", pidFile))
	if err != nil {
		t.Fatalf("successful command with a descendant holding the pipe returned %v", err)
	}
	if out != "ok\n" {
		t.Fatalf("output = %q, want %q", out, "ok\n")
	}
	waitGone(t, readPid(t, pidFile))
}

func TestSuperviseForwardsSIGINTToTheGroup(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	registered := make(chan chan<- os.Signal, 1)
	prev := notifySignals
	notifySignals = func(c chan<- os.Signal, _ ...os.Signal) { registered <- c }
	t.Cleanup(func() { notifySignals = prev })

	ready := filepath.Join(t.TempDir(), "ready")
	c := exec.Command(os.Args[0], "-test.run=^TestDeadlineSignalHelper$")
	c.Env = append(os.Environ(), signalHelperEnv+"="+ready)
	done := make(chan error, 1)
	go func() { done <- Run(c) }()

	var forward chan<- os.Signal
	select {
	case forward = <-registered:
	case <-time.After(10 * time.Second):
		t.Fatal("supervise never registered for signals")
	}
	waitFile(t, ready)
	// Delivered as if the terminal or a parent had sent SIGINT to DVA.
	forward <- os.Interrupt
	select {
	case err := <-done:
		exitErr, ok := errors.AsType[*exec.ExitError](err)
		if !ok || exitErr.ExitCode() != 42 {
			t.Fatalf("Run error = %v, want exit 42 from the helper that received SIGINT", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("SIGINT was not forwarded to the supervised group")
	}
}

// TestDeadlineSignalHelper is the child of TestSuperviseForwardsSIGINTToTheGroup.
// signal.Notify installs a handler even when SIGINT was inherited as ignored,
// so the result does not depend on how the test runner was started.
func TestDeadlineSignalHelper(t *testing.T) {
	ready := os.Getenv(signalHelperEnv)
	if ready == "" {
		t.Skip("helper process for TestSuperviseForwardsSIGINTToTheGroup")
	}
	got := make(chan os.Signal, 1)
	signal.Notify(got, os.Interrupt)
	if err := os.WriteFile(ready, nil, 0o600); err != nil {
		os.Exit(2)
	}
	select {
	case <-got:
		os.Exit(42)
	case <-time.After(20 * time.Second):
		os.Exit(3)
	}
}

// TestRunProcessGroupByMode pins where the command runs: without either
// deadline variable (and for an interactive command) exactly as before, in
// DVA's own process group; under DVA_DEADLINE as the leader of its own group.
func TestRunProcessGroupByMode(t *testing.T) {
	for _, tc := range []struct {
		name        string
		deadline    bool
		interactive bool
		ownGroup    bool
	}{
		{name: "no deadline env", deadline: false, ownGroup: false},
		{name: "deadline", deadline: true, ownGroup: true},
		{name: "deadline, interactive stdin", deadline: true, interactive: true, ownGroup: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.deadline {
				setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
			} else {
				clearExternalDeadline(t)
			}
			setInteractive(t, tc.interactive)
			pidFile := filepath.Join(t.TempDir(), "pid")
			c := exec.Command("sh", "-c", `echo $$ > "$1"; sleep 2`, "sh", pidFile)
			done := make(chan error, 1)
			go func() { done <- Run(c) }()
			pid := readPid(t, pidFile)
			pgid, err := syscall.Getpgid(pid)
			if err != nil {
				t.Fatal(err)
			}
			if own := pgid == pid; own != tc.ownGroup || (!own && pgid != syscall.Getpgrp()) {
				t.Fatalf("child pgid %d (pid %d, test pgrp %d), want own group = %v", pgid, pid, syscall.Getpgrp(), tc.ownGroup)
			}
			if err := <-done; err != nil {
				t.Fatalf("Run returned %v", err)
			}
			if !tc.deadline && c.Env != nil {
				t.Fatalf("Run without DVA_DEADLINE rewrote the environment: %v", c.Env)
			}
		})
	}
}

// readPid polls path until it holds a whole pid.
func readPid(t *testing.T, path string) int {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		data, err := os.ReadFile(path)
		if err != nil || !strings.HasSuffix(string(data), "\n") {
			continue
		}
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 1 {
			return pid
		}
	}
	t.Fatalf("no pid written to %s", path)
	return 0
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(path); err == nil {
			return
		}
	}
	t.Fatalf("%s never appeared", path)
}

// waitGone fails unless pid stops existing. The killed grandchild is
// reparented and reaped by init, so a short poll covers the reap.
func waitGone(t *testing.T, pid int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
	t.Fatalf("grandchild pid %d survived; the supervised group was not cleaned up", pid)
}
