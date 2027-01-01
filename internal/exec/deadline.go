package exec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/procgroup"
)

// ChildExitError carries the exit status of a command DVA supervised in place
// of replacing its own process (see ExecReplaceArgv under DVA_DEADLINE). The
// CLI exits with Code without adding its own message, as syscall.Exec would.
type ChildExitError struct {
	Code int
	Err  error
}

func (e *ChildExitError) Error() string { return fmt.Sprintf("command exited with status %d", e.Code) }
func (e *ChildExitError) Unwrap() error { return e.Err }

// Run runs a prepared command and waits for it. Without DVA_DEADLINE this is
// c.Run(), unchanged. With DVA_DEADLINE it refuses an invalid or expired value
// before starting and otherwise supervises c until the external deadline: c
// leads its own process group, DVA forwards INT/TERM/HUP to that group, and at
// the deadline the group is terminated with the same TERM→grace→KILL sequence
// CI steps use. Descendants left in the group are swept when c exits, so a
// bounded run leaks no processes. DVA_TIME_BUDGET_SECONDS was already
// converted to DVA_DEADLINE by Start.
//
// Interactive commands are not deadline-supervised: when c reads DVA's
// controlling terminal, c.Run() runs it in the terminal's foreground group as
// before (an expired deadline is still refused). A separate group would stop
// it with SIGTTIN on a terminal read and send Ctrl-C/Ctrl-Z/SIGWINCH to DVA.
// The agent hook that sets DVA_DEADLINE never targets interactive commands.
func Run(c *exec.Cmd) error {
	d, err := deadline.Start(time.Now())
	if err != nil {
		return err
	}
	if d == nil {
		return c.Run()
	}
	if interactiveStdin(c.Stdin) {
		noteInteractiveBypass()
		return c.Run()
	}
	return supervise(d, c)
}

// bypassNotice receives the one-line notice that a set deadline is not
// enforced for an interactive command. A variable so tests can capture it.
var bypassNotice io.Writer = os.Stderr

// noteInteractiveBypass says, once per command, that DVA_DEADLINE is set but
// not enforced, so the caller never mistakes the run for a bounded one.
func noteInteractiveBypass() {
	_, _ = fmt.Fprintf(bypassNotice, "dva: %s not enforced: interactive terminal command\n", deadline.Env)
}

// interactiveStdin reports whether stdin is DVA's controlling terminal. A
// variable so tests do not depend on how `go test` was started.
var interactiveStdin = func(stdin io.Reader) bool {
	f, ok := stdin.(*os.File)
	return ok && procgroup.ControllingTerminal(f)
}

// notifySignals registers the signals supervise forwards. A variable so a test
// can deliver a signal without signalling its own process.
var notifySignals = signal.Notify

// supervise runs c under the external deadline d. The returned error is
// c.Wait's result, or an error wrapping *deadline.ExceededError when d was the
// binding limit.
//
// Limitation: c leads its own process group, so it is outside DVA's group. If
// DVA itself is killed with SIGKILL it cannot forward or terminate anything,
// and c keeps running until its own end; macOS has no Pdeathsig to tie c to
// DVA. Every catchable signal (INT/TERM/HUP) is forwarded to c's group.
func supervise(d *deadline.Deadline, c *exec.Cmd) error {
	ctx, cancel := d.Bound(context.Background())
	defer cancel()
	if c.Env == nil {
		c.Env = os.Environ()
	}
	// A nested DVA inherits exactly the caller's deadline: min() composes in
	// the child, and no configuration layer can move it.
	c.Env = deadline.Environ(c.Env, d)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	signals := make(chan os.Signal, 4)
	notifySignals(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	terminated, err := waitGroup(ctx, c, signals)
	if terminated {
		return fmt.Errorf("%w (command: %s)", context.Cause(ctx), strings.Join(c.Args, " "))
	}
	return err
}

// waitGroup runs c as the leader of its own process group until c exits or ctx ends. Nothing is
// left in the group either way. terminated reports that ctx ended first.
func waitGroup(ctx context.Context, c *exec.Cmd, signals <-chan os.Signal) (terminated bool, err error) {
	procgroup.Configure(c)
	if c.WaitDelay == 0 {
		// A background descendant holding output pipes must not keep Wait
		// blocked after the leader exited; the group is swept afterwards.
		// Wait then reports exec.ErrWaitDelay for a leader that succeeded,
		// which the wait branch below treats as the success it is.
		c.WaitDelay = time.Second
	}
	if err := c.Start(); err != nil {
		return false, err
	}
	pid := c.Process.Pid
	waited := make(chan error, 1)
	go func() { waited <- c.Wait() }()
	for {
		select {
		case err := <-waited:
			procgroup.Cleanup(pid)
			// Wait returns ErrWaitDelay only when the leader itself exited 0
			// and a descendant still held an output pipe; that descendant
			// was just swept, so the command succeeded.
			if errors.Is(err, exec.ErrWaitDelay) && c.ProcessState != nil && c.ProcessState.Success() {
				return false, nil
			}
			return false, err
		case sig := <-signals:
			procgroup.Signal(pid, sig)
		case <-ctx.Done():
			procgroup.Terminate(pid, waited)
			return true, nil
		}
	}
}

// replaceSupervised stands in for syscall.Exec when DVA_DEADLINE is set: DVA
// cannot bound a process image it has replaced itself with, so it stays the
// parent and reports the child's exit status as its own.
func replaceSupervised(d *deadline.Deadline, binary, dir string, cmdLine, environ []string) error {
	c := exec.Command(binary, cmdLine[1:]...)
	c.Args = cmdLine
	c.Dir = dir
	c.Env = environ
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := supervise(d, c)
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return &ChildExitError{Code: exitCode(exitErr), Err: err}
	}
	return err
}

func exitCode(exitErr *exec.ExitError) int {
	if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	if code := exitErr.ExitCode(); code > 0 {
		return code
	}
	return 1
}

// captureSupervised runs c with stdout and stderr combined into one buffer.
func captureSupervised(d *deadline.Deadline, c *exec.Cmd, combined bool) (string, error) {
	var out bytes.Buffer
	c.Stdout = &out
	if combined {
		c.Stderr = &out
	}
	err := supervise(d, c)
	return out.String(), err
}
