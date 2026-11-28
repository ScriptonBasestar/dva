//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/ScriptonBasestar/dva/internal/procgroup"
)

func tryLock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) }
func lockContended(err error) bool {
	return errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN)
}
func unlock(f *os.File) error               { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }
func resourceProcessGroupGone(pid int) bool { return errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH) }

// Process-group start and termination are shared with DVA_DEADLINE
// supervision in internal/exec through internal/procgroup.
func startProcess(cmd *exec.Cmd) error { return procgroup.Start(cmd) }
func cleanupGroup(pid int)             { procgroup.Cleanup(pid) }
func terminateProcessGroup(pid int, waited <-chan error) {
	procgroup.Terminate(pid, waited)
}

func signalCompositionGroup(pid int) { _ = syscall.Kill(-pid, syscall.SIGTERM) }

// TERM was already sent before draining child supervisors. Do not start another
// 750ms grace per ancestor after the shared drain; charge elapsed time once.
func finishCompositionGroup(pid int, waited <-chan error, signaledAt time.Time) {
	remaining := max(time.Duration(0), procgroup.TerminateGrace-time.Since(signaledAt))
	select {
	case <-waited: //nolint:errcheck // expected signalled exit
	case <-time.After(remaining):
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		<-waited //nolint:errcheck // expected signalled exit
	}
	cleanupGroup(pid)
}
