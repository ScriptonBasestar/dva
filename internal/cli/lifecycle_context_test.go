package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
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

func TestLifecycleCommandContextEndsAtDeadlineAndExits124(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(100*time.Millisecond).UTC().Format(time.RFC3339Nano))
	ctx, finish, err := lifecycleCommandContext(&cobra.Command{})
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
	setExternalDeadline(t, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano))
	ctx, finish, err := lifecycleCommandContext(&cobra.Command{})
	if err != nil {
		t.Fatalf("an expired value must not refuse the context (dry-run starts nothing): %v", err)
	}
	defer finish(nil)
	if ctx.Err() == nil || !deadline.Binding(ctx, nil) {
		t.Fatalf("ctx.Err() = %v, cause = %v; an expired DVA_DEADLINE must end lifecycle waits at once", ctx.Err(), context.Cause(ctx))
	}
}

func TestLifecycleCommandContextRejectsInvalidDeadline(t *testing.T) {
	setExternalDeadline(t, "soon")
	if _, _, err := lifecycleCommandContext(&cobra.Command{}); err == nil {
		t.Fatal("invalid DVA_DEADLINE accepted")
	} else if _, ok := errors.AsType[*deadline.InvalidError](err); !ok {
		t.Fatalf("error = %v, want *deadline.InvalidError", err)
	}
}

func TestLifecycleCommandContextWithoutDeadlineIsUnbounded(t *testing.T) {
	for _, name := range []string{deadline.Env, deadline.BudgetEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	ctx, finish, err := lifecycleCommandContext(&cobra.Command{})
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
