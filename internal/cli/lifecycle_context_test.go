package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// withoutDeadlineEnv drops both deadline inputs from env.
func withoutDeadlineEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if !strings.HasPrefix(entry, deadline.Env+"=") && !strings.HasPrefix(entry, deadline.BudgetEnv+"=") {
			out = append(out, entry)
		}
	}
	return out
}

// pinDryRun sets the dryRun global for the test and restores it afterwards.
func pinDryRun(t *testing.T, v bool) {
	t.Helper()
	old := dryRun
	dryRun = v
	t.Cleanup(func() { dryRun = old })
}

func expiredDeadline() string {
	return time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
}

func TestLifecycleCommandContextEndsAtDeadlineAndExits124(t *testing.T) {
	pinDryRun(t, false)
	setExternalDeadline(t, time.Now().Add(100*time.Millisecond).UTC().Format(time.RFC3339Nano))
	ctx, finish, err := lifecycleCommandContext(&cobra.Command{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("lifecycle context outlived DVA_DEADLINE")
	}
	// A readiness wait that returns only ctx.Err() still exits 124: finish
	// attaches the external cause.
	waitErr := fmt.Errorf("wait for ready: %w", ctx.Err())
	finish(&waitErr)
	if !externalDeadlineFailure(waitErr) || !strings.Contains(waitErr.Error(), "binding limit") {
		t.Fatalf("lifecycle error = %v, want DVA_DEADLINE named as the binding limit (exit %d)", waitErr, deadlineExitCode)
	}
}

func TestLifecycleCommandContextWithExpiredDeadlineIsAlreadyDone(t *testing.T) {
	pinDryRun(t, false)
	setExternalDeadline(t, expiredDeadline())
	ctx, finish, err := lifecycleCommandContext(&cobra.Command{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer finish(nil)
	if ctx.Err() == nil || !deadline.Binding(ctx, nil) {
		t.Fatalf("ctx.Err() = %v, cause = %v; an expired DVA_DEADLINE must end lifecycle work at once", ctx.Err(), context.Cause(ctx))
	}
}

func TestLifecycleCommandContextDryRunIgnoresDeadline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		global bool
		args   []string
	}{
		{name: "flag in args", args: []string{"--dry-run"}},
		{name: "flag after a plan name", args: []string{"preview", "--dry-run"}},
		{name: "consumed by the hook wrapper", global: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pinDryRun(t, tc.global)
			setExternalDeadline(t, expiredDeadline())
			ctx, finish, err := lifecycleCommandContext(&cobra.Command{}, tc.args)
			if err != nil {
				t.Fatal(err)
			}
			defer finish(nil)
			if ctx.Err() != nil || deadline.FromContext(ctx) != nil {
				t.Fatalf("dry-run context bound DVA_DEADLINE: err = %v", ctx.Err())
			}
		})
	}
	// After the terminator, --dry-run is backend input, not a dry run.
	pinDryRun(t, false)
	setExternalDeadline(t, expiredDeadline())
	ctx, finish, err := lifecycleCommandContext(&cobra.Command{}, []string{"--", "--dry-run"})
	if err != nil {
		t.Fatal(err)
	}
	defer finish(nil)
	if ctx.Err() == nil {
		t.Fatal("--dry-run after -- was taken as a dry run")
	}
}

func TestLifecycleCommandContextRejectsInvalidDeadline(t *testing.T) {
	setExternalDeadline(t, "soon")
	if _, _, err := lifecycleCommandContext(&cobra.Command{}, nil); err == nil {
		t.Fatal("invalid DVA_DEADLINE accepted")
	} else if _, ok := errors.AsType[*deadline.InvalidError](err); !ok {
		t.Fatalf("error = %v, want *deadline.InvalidError", err)
	}
}

func TestLifecycleCommandContextWithoutDeadlineIsUnbounded(t *testing.T) {
	pinDryRun(t, false)
	for _, name := range []string{deadline.Env, deadline.BudgetEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	ctx, finish, err := lifecycleCommandContext(&cobra.Command{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := ctx.Deadline(); ok || deadline.FromContext(ctx) != nil {
		t.Fatal("lifecycle context gained a deadline with neither variable set")
	}
	ordinary := errors.New("compose failed")
	got := ordinary
	finish(&got)
	if got != ordinary {
		t.Fatalf("finish changed an error the deadline did not cause: %v", got)
	}
}

// deadlineStackConfig is a script entry whose every real action leaves a
// marker, so a marker's absence proves nothing started.
const deadlineStackConfig = `stack:
  marker:
    default_runner: script
    runners:
      script:
        up: "touch STARTED"
        stop: "touch STOPPED"
        down: "touch DOWNED"
`

func deadlineStack(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(deadlineStackConfig), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	t.Chdir(dir)
	oldCfg, oldEnv := cfg, env
	cfg, env = nil, nil
	t.Cleanup(func() { cfg, env = oldCfg, oldEnv })
	return dir
}

func assertNoMarkers(t *testing.T, dir, what string) {
	t.Helper()
	for _, marker := range []string{"STARTED", "STOPPED", "DOWNED"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			t.Fatalf("%s ran a real action (%s exists)", what, marker)
		}
	}
}

func runLifecycleRunE(t *testing.T, c *cobra.Command, args []string) (string, error) {
	t.Helper()
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	return captureCommandStderr(t, func() error { return c.RunE(cmd, args) })
}

// TestLifecycleDryRunWorksWithExpiredDeadline drives up, stop and restart
// through their RunE (the orchestrator checks ctx.Err() before reading
// DryRun, so a bound context would end the preview with exit 124).
func TestLifecycleDryRunWorksWithExpiredDeadline(t *testing.T) {
	for _, tc := range []struct {
		name string
		cmd  *cobra.Command
	}{
		{"dva up", upCmd},
		{"dva stop", stopCmd},
		{"dva restart", restartCmd},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := deadlineStack(t)
			pinDryRun(t, false) // set by the command's own --dry-run parsing
			setExternalDeadline(t, expiredDeadline())
			out, err := runLifecycleRunE(t, tc.cmd, []string{"--dry-run"})
			if err != nil {
				t.Fatalf("%s --dry-run with an expired DVA_DEADLINE: %v\n%s", tc.name, err, out)
			}
			assertNoMarkers(t, dir, tc.name+" --dry-run")
		})
	}
}

func TestUpWithExpiredDeadlineExits124WithoutStarting(t *testing.T) {
	dir := deadlineStack(t)
	pinDryRun(t, false)
	setExternalDeadline(t, expiredDeadline())
	out, err := runLifecycleRunE(t, upCmd, nil)
	if err == nil || !externalDeadlineFailure(err) {
		t.Fatalf("dva up with an expired DVA_DEADLINE: err = %v (want exit %d)\n%s", err, deadlineExitCode, out)
	}
	if !strings.Contains(err.Error(), deadline.Env) {
		t.Fatalf("error %q does not name %s", err, deadline.Env)
	}
	assertNoMarkers(t, dir, "dva up with an expired deadline")
}

// TestUpWithoutDeadlineStarts is the non-vacuity control: the same fixture
// does leave STARTED when nothing stops it.
func TestUpWithoutDeadlineStarts(t *testing.T) {
	dir := deadlineStack(t)
	pinDryRun(t, false)
	for _, name := range []string{deadline.Env, deadline.BudgetEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	if out, err := runLifecycleRunE(t, upCmd, nil); err != nil {
		t.Fatalf("dva up: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "STARTED")); err != nil {
		t.Fatalf("fixture never starts, so the absence checks above prove nothing: %v", err)
	}
}
