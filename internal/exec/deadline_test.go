package exec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/deadline"
)

func TestRunRefusesInvalidDeadlineBeforeStarting(t *testing.T) {
	t.Setenv(deadline.Env, "next tuesday")
	marker := t.TempDir() + "/started"
	err := Run(exec.Command("touch", marker))
	if _, ok := errors.AsType[*deadline.InvalidError](err); !ok {
		t.Fatalf("Run error = %v, want *deadline.InvalidError", err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("command started despite an invalid DVA_DEADLINE")
	}
}

func TestRunRefusesExpiredDeadlineBeforeStarting(t *testing.T) {
	t.Setenv(deadline.Env, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano))
	marker := t.TempDir() + "/started"
	err := Run(exec.Command("touch", marker))
	if _, ok := errors.AsType[*deadline.ExpiredError](err); !ok {
		t.Fatalf("Run error = %v, want *deadline.ExpiredError", err)
	}
	if !strings.Contains(err.Error(), deadline.Env) {
		t.Fatalf("refusal %q does not name %s", err, deadline.Env)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("command started despite an expired DVA_DEADLINE")
	}
}

func TestRunTerminatesAtDeadlineAndReportsItBinding(t *testing.T) {
	t.Setenv(deadline.Env, time.Now().Add(300*time.Millisecond).UTC().Format(time.RFC3339Nano))
	started := time.Now()
	// The background sleep is a descendant in the same group; it must not
	// keep Run waiting past the deadline.
	err := Run(exec.Command("sh", "-c", "sleep 30 & sleep 30"))
	if elapsed := time.Since(started); elapsed > 10*time.Second {
		t.Fatalf("Run returned after %v; the deadline did not bound it", elapsed)
	}
	if !deadline.Binding(nil, err) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run error = %v, want DVA_DEADLINE binding", err)
	}
	if !strings.Contains(err.Error(), "binding limit") {
		t.Fatalf("error %q does not say DVA_DEADLINE was the binding limit", err)
	}
}

func TestRunPassesDeadlineToChildUnchanged(t *testing.T) {
	value := time.Now().Add(time.Hour).Format(time.RFC3339)
	t.Setenv(deadline.Env, value)
	c := exec.Command("sh", "-c", `printf %s "$DVA_DEADLINE"`)
	c.Env = []string{deadline.Env + "=2099-01-01T00:00:00Z", "PATH=/usr/bin:/bin"}
	out, err := captureSupervisedForTest(c)
	if err != nil {
		t.Fatal(err)
	}
	if out != value {
		t.Fatalf("child saw DVA_DEADLINE=%q, want the caller's %q (a config layer must not lengthen it)", out, value)
	}
}

func captureSupervisedForTest(c *exec.Cmd) (string, error) {
	d, err := deadline.Start(time.Now())
	if err != nil {
		return "", err
	}
	return captureSupervised(d, c, false)
}

func TestReplaceSupervisedReportsChildExitStatus(t *testing.T) {
	t.Setenv(deadline.Env, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	// ExecReplaceArgv supervises instead of replacing under DVA_DEADLINE, so
	// the TASK-144 guard is not reached and the test process survives.
	err := ExecReplaceArgv([]string{"sh", "-c", "exit 7"}, []string{"PATH=/usr/bin:/bin"})
	exitErr, ok := errors.AsType[*ChildExitError](err)
	if !ok || exitErr.Code != 7 {
		t.Fatalf("ExecReplaceArgv error = %v, want *ChildExitError{Code: 7}", err)
	}
	if err := ExecReplaceArgv([]string{"true"}, []string{"PATH=/usr/bin:/bin"}); err != nil {
		t.Fatalf("successful supervised replace returned %v", err)
	}
}

func TestReplaceProcessArgvRefusesExpiredDeadline(t *testing.T) {
	t.Setenv(deadline.Env, time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano))
	err := ReplaceProcessArgv([]string{"true"}, nil)
	if _, ok := errors.AsType[*deadline.ExpiredError](err); !ok {
		t.Fatalf("ReplaceProcessArgv error = %v, want *deadline.ExpiredError", err)
	}
}
