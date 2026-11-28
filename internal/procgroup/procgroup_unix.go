//go:build darwin || linux || freebsd || netbsd || openbsd

package procgroup

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ControllingTerminal reports whether f is this process's controlling terminal
// (TIOCGPGRP succeeds only there). A child moved into its own process group
// would leave that terminal's foreground group: a terminal read stops it with
// SIGTTIN, and Ctrl-C, Ctrl-Z and SIGWINCH reach DVA instead of the child. So a
// command reading such a terminal must never be placed in a separate group.
func ControllingTerminal(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := unix.IoctlGetInt(int(f.Fd()), unix.TIOCGPGRP)
	return err == nil
}

// Supported reports whether whole-group termination is available.
const Supported = true

// Configure makes cmd the leader of a new process group, keeping any other
// SysProcAttr settings the caller chose.
func Configure(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// Start configures cmd as a group leader and starts it.
func Start(cmd *exec.Cmd) error {
	Configure(cmd)
	return cmd.Start()
}

// Signal delivers sig to every process in the group led by pid.
func Signal(pid int, sig os.Signal) {
	if s, ok := sig.(syscall.Signal); ok && pid > 1 {
		_ = syscall.Kill(-pid, s)
	}
}

// Cleanup removes processes left in the group after its leader was reaped.
func Cleanup(pid int) {
	if pid <= 1 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	time.Sleep(20 * time.Millisecond)
	_ = syscall.Kill(-pid, syscall.SIGKILL)
}

// Terminate ends the group led by pid: TERM, wait up to TerminateGrace for the
// leader's Wait result on waited, then KILL, and finally sweep the group.
// waited must deliver the leader's cmd.Wait result exactly once.
func Terminate(pid int, waited <-chan error) {
	if pid <= 1 {
		<-waited //nolint:errcheck // expected signalled exit
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	select {
	case <-waited: //nolint:errcheck // expected signalled exit
	case <-time.After(TerminateGrace):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-waited //nolint:errcheck // expected signalled exit
	}
	Cleanup(pid)
}
