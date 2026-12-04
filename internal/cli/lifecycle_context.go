package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// lifecycleSignalContext ends on INT, TERM or HUP. Read-only lifecycle queries
// (status) use it directly, so they stay usable after DVA_DEADLINE expired.
func lifecycleSignalContext(cmd *cobra.Command) (context.Context, context.CancelFunc) {
	parent := cmd.Context()
	if parent == nil {
		parent = context.Background()
	}
	return signal.NotifyContext(parent, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

// lifecycleCommandContext bounds start, stop and restart on every routing path:
// the signal context, further limited by DVA_DEADLINE when it is set, so
// in-process waits (composition readiness, tunnel readiness, `up --wait`) end
// at the deadline like the subprocesses they wait on. Without either deadline
// variable the context is exactly the signal context (Bound(nil) returns it).
//
// A dry run (--dry-run in args, or the dryRun global a hook wrapper already
// consumed it into) starts nothing, so it gets the signal context only: an
// expired value does not stop the preview, as `dva ci --dry-run` shows an
// expired value instead of refusing it. Otherwise an expired value makes the
// bound context already done, so the first ctx check or wait ends the command
// before anything starts, and every subprocess or process start also refuses
// the expired value itself (dvaexec.Run, startLocalProcess).
//
// finish must be deferred with the command's error. It stops both contexts
// and, when the deadline ended the context and the command failed, attaches
// the *deadline.ExceededError cause, so the CLI exits 124 (deadlineExitCode)
// even when the failing step returned only ctx.Err().
func lifecycleCommandContext(cmd *cobra.Command, args []string) (ctx context.Context, finish func(*error), err error) {
	ext, err := deadline.FromEnvironment()
	if err != nil {
		return nil, nil, err
	}
	if lifecycleDryRun(args) {
		ext = nil
	}
	signalCtx, stop := lifecycleSignalContext(cmd)
	ctx, cancel := ext.Bound(signalCtx)
	finish = func(errp *error) {
		if errp != nil && *errp != nil && !deadline.Binding(context.Background(), *errp) && deadline.Binding(ctx, nil) {
			*errp = fmt.Errorf("%w (%w)", *errp, context.Cause(ctx))
		}
		cancel()
		stop()
	}
	return ctx, finish, nil
}

// lifecycleDryRun reports whether the lifecycle command is a dry run. The
// commands set DisableFlagParsing and parse --dry-run themselves later, so the
// raw args are read here with the same reader the hook wrapper uses (it stops
// at the -- terminator); a wrapper that already consumed the flag set dryRun.
func lifecycleDryRun(args []string) bool {
	if dryRun {
		return true
	}
	_, found := consumeDryRunFlag(args)
	return found
}
