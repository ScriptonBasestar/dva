package exec

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// setExternalDeadline sets DVA_DEADLINE, clears DVA_TIME_BUDGET_SECONDS (a
// budget exported by whoever runs the tests must not shorten the value under
// test) and pins stdin as non-interactive, so the result does not depend on
// whether `go test` was started from a terminal. Cleanup restores all three.
func setExternalDeadline(t *testing.T, value string) {
	t.Helper()
	t.Setenv(deadline.BudgetEnv, "")
	os.Unsetenv(deadline.BudgetEnv)
	t.Setenv(deadline.Env, value)
	setInteractive(t, false)
}

// clearExternalDeadline unsets both deadline inputs for the test.
func clearExternalDeadline(t *testing.T) {
	t.Helper()
	for _, name := range []string{deadline.Env, deadline.BudgetEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	setInteractive(t, false)
}

func setInteractive(t *testing.T, interactive bool) {
	t.Helper()
	prev := interactiveStdin
	interactiveStdin = func(io.Reader) bool { return interactive }
	t.Cleanup(func() { interactiveStdin = prev })
}

func TestRunRefusesInvalidDeadlineBeforeStarting(t *testing.T) {
	setExternalDeadline(t, "next tuesday")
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
	for _, interactive := range []bool{false, true} {
		setExternalDeadline(t, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano))
		setInteractive(t, interactive)
		marker := t.TempDir() + "/started"
		err := Run(exec.Command("touch", marker))
		if _, ok := errors.AsType[*deadline.ExpiredError](err); !ok {
			t.Fatalf("interactive=%v: Run error = %v, want *deadline.ExpiredError", interactive, err)
		}
		if !strings.Contains(err.Error(), deadline.Env) {
			t.Fatalf("refusal %q does not name %s", err, deadline.Env)
		}
		if _, statErr := os.Stat(marker); statErr == nil {
			t.Fatalf("interactive=%v: command started despite an expired DVA_DEADLINE", interactive)
		}
	}
}

func TestRunPassesDeadlineToChildUnchanged(t *testing.T) {
	value := time.Now().Add(time.Hour).Format(time.RFC3339)
	setExternalDeadline(t, value)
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
	setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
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

func TestReplaceSupervisedReportsSignalledChildAs128PlusSignal(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	// SIGKILL (9) cannot be ignored or trapped, whatever the test runner's
	// signal dispositions are, so the shell always dies by the signal.
	err := ExecReplaceArgv([]string{"sh", "-c", "kill -KILL $$"}, []string{"PATH=/usr/bin:/bin"})
	exitErr, ok := errors.AsType[*ChildExitError](err)
	if !ok || exitErr.Code != 128+9 {
		t.Fatalf("ExecReplaceArgv error = %v, want *ChildExitError{Code: 137}", err)
	}
}

func TestExecReplaceArgvKeepsExecForInteractiveStdin(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	setInteractive(t, true)
	t.Setenv("DVA_EXEC_REPLACE_OK", "")
	// Reaching the TASK-144 guard proves the syscall.Exec path was chosen; the
	// guard panics before the test binary could be replaced.
	var err error
	r := panicOf(func() { err = ExecReplaceArgv([]string{"true"}, []string{"PATH=/usr/bin:/bin"}) })
	if msg, _ := r.(string); !strings.Contains(msg, "TASK-144") {
		t.Fatalf("panic = %v, err = %v; an interactive command must keep the syscall.Exec path", r, err)
	}
}

func captureBypassNotice(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := bypassNotice
	bypassNotice = &buf
	t.Cleanup(func() { bypassNotice = prev })
	return &buf
}

const wantBypassNotice = "dva: DVA_DEADLINE not enforced: interactive terminal command\n"

func TestInteractiveBypassNoticeOnlyWhenDeadlineSet(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	setInteractive(t, true)
	notice := captureBypassNotice(t)
	if err := Run(exec.Command("true")); err != nil {
		t.Fatal(err)
	}
	if notice.String() != wantBypassNotice {
		t.Fatalf("notice with DVA_DEADLINE set = %q, want %q", notice, wantBypassNotice)
	}

	clearExternalDeadline(t)
	setInteractive(t, true)
	notice.Reset()
	if err := Run(exec.Command("true")); err != nil {
		t.Fatal(err)
	}
	if notice.Len() != 0 {
		t.Fatalf("notice without DVA_DEADLINE = %q, want none", notice)
	}
}

func TestExecReplaceArgvInteractiveBypassPrintsNotice(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	setInteractive(t, true)
	t.Setenv("DVA_EXEC_REPLACE_OK", "")
	notice := captureBypassNotice(t)
	_ = panicOf(func() { _ = ExecReplaceArgv([]string{"true"}, []string{"PATH=/usr/bin:/bin"}) })
	if notice.String() != wantBypassNotice {
		t.Fatalf("notice = %q, want %q before the exec", notice, wantBypassNotice)
	}
}

func panicOf(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

func TestReplaceProcessArgvRefusesExpiredDeadline(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano))
	err := ReplaceProcessArgv([]string{"true"}, nil)
	if _, ok := errors.AsType[*deadline.ExpiredError](err); !ok {
		t.Fatalf("ReplaceProcessArgv error = %v, want *deadline.ExpiredError", err)
	}
}
