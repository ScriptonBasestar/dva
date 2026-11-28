package exec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
// bounded run leaks no processes. Supervision is for non-interactive runs: c
// is not in the terminal's foreground group, so a terminal read can SIGTTIN.
// DVA_TIME_BUDGET_SECONDS was already converted to DVA_DEADLINE by Start.
func Run(c *exec.Cmd) error {
	d, err := deadline.Start(time.Now())
	if err != nil {
		return err
	}
	if d == nil {
		return c.Run()
	}
	return supervise(d, c)
}

// supervise runs c under the external deadline d. The returned error is
// c.Wait's result, or an error wrapping *deadline.ExceededError when d was the
// binding limit.
func supervise(d *deadline.Deadline, c *exec.Cmd) error {
	ctx, cancel := d.Bound(context.Background())
	defer cancel()
	if c.Env == nil {
		c.Env = os.Environ()
	}
	// A nested DVA inherits exactly the caller's deadline: min() composes in
	// the child, and no configuration layer can move it.
	c.Env = deadline.Environ(c.Env, d)
	procgroup.Configure(c)
	if c.WaitDelay == 0 {
		// A background descendant holding output pipes must not keep Wait
		// blocked after the leader exited; the group is swept afterwards.
		c.WaitDelay = time.Second
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(signals)
	if err := c.Start(); err != nil {
		return err
	}
	pid := c.Process.Pid
	waited := make(chan error, 1)
	go func() { waited <- c.Wait() }()
	for {
		select {
		case err := <-waited:
			procgroup.Cleanup(pid)
			return err
		case sig := <-signals:
			procgroup.Signal(pid, sig)
		case <-ctx.Done():
			procgroup.Terminate(pid, waited)
			return fmt.Errorf("%w (command: %s)", context.Cause(ctx), strings.Join(c.Args, " "))
		}
	}
}

// replaceSupervised stands in for syscall.Exec when DVA_DEADLINE is set: DVA
// cannot bound a process image it has replaced itself with, so it stays the
// parent and reports the child's exit status as its own.
func replaceSupervised(d *deadline.Deadline, binary string, cmdLine, environ []string) error {
	c := exec.Command(binary, cmdLine[1:]...)
	c.Args = cmdLine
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
