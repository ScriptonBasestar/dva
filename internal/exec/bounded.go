package exec

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
)

// BoundedCommand is a non-interactive command whose run time and output are limited.
type BoundedCommand struct {
	Argv []string
	Dir  string
	// Env is the whole environment of the child. Nothing of DVA's own is added.
	Env   []string
	Stdin []byte
	// MaxStdout ends the command when it writes more. StderrTail is how much of the end of
	// stderr is kept.
	MaxStdout  int
	StderrTail int
}

// BoundedResult is what a BoundedCommand left behind. A cut stream lost its end (stdout) or its
// beginning (stderr).
type BoundedResult struct {
	ExitCode  int // -1 when a signal ended the command
	Stdout    []byte
	StdoutCut bool
	Stderr    []byte
	StderrCut bool
}

// RunBounded runs c in its own process group and terminates the whole group when ctx ends or
// stdout exceeds its limit. An exit status other than 0 is a result, not an error. The error is
// the cause of ctx when that ended the command, or says why the command could not start.
//
// Signals to DVA reach the group only through ctx.
func RunBounded(ctx context.Context, c BoundedCommand) (BoundedResult, error) {
	if len(c.Argv) == 0 {
		return BoundedResult{}, errors.New("no program to run")
	}
	if ctx.Err() != nil {
		return BoundedResult{}, context.Cause(ctx)
	}
	limited, stop := context.WithCancel(ctx)
	defer stop()
	stdout := &headBuffer{limit: c.MaxStdout, full: stop}
	stderr := &tailBuffer{limit: c.StderrTail}
	cmd := exec.Command(c.Argv[0], c.Argv[1:]...)
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = c.Dir, bytes.NewReader(c.Stdin), stdout, stderr
	// A nil Env would mean DVA's own environment.
	cmd.Env = append([]string{}, c.Env...)

	terminated, err := waitGroup(limited, cmd, nil)
	result := BoundedResult{Stdout: stdout.data, StdoutCut: stdout.cut, Stderr: stderr.tail()}
	result.StderrCut = stderr.cut
	if cmd.ProcessState != nil {
		result.ExitCode = cmd.ProcessState.ExitCode()
	}
	if terminated && !stdout.cut {
		return result, context.Cause(ctx)
	}
	if _, exited := errors.AsType[*exec.ExitError](err); exited {
		err = nil
	}
	return result, err
}

// headBuffer keeps the first limit bytes and calls full at the first byte beyond them.
type headBuffer struct {
	data  []byte
	limit int
	cut   bool
	full  func()
}

func (b *headBuffer) Write(p []byte) (int, error) {
	room := b.limit - len(b.data)
	if len(p) > room {
		b.data = append(b.data, p[:room]...)
		b.cut = true
		b.full()
		return len(p), nil
	}
	b.data = append(b.data, p...)
	return len(p), nil
}

// tailBuffer keeps the last limit bytes, using at most about twice as much memory.
type tailBuffer struct {
	data  []byte
	limit int
	cut   bool
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(p) > b.limit {
		p = p[len(p)-b.limit:]
		b.cut = true
	}
	if len(b.data)+len(p) > 2*b.limit {
		b.data = append(b.data[:0], b.tail()...)
	}
	b.data = append(b.data, p...)
	return n, nil
}

func (b *tailBuffer) tail() []byte {
	if len(b.data) > b.limit {
		b.cut = true
		return b.data[len(b.data)-b.limit:]
	}
	return b.data
}
