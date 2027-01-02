//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package cirun

import (
	"errors"
	"os"
	"os/exec"
	"time"
)

func tryLock(*os.File) error {
	return errors.New("dva ci locking is unsupported on this operating system")
}
func unlock(*os.File) error                           { return nil }
func resourceProcessGroupGone(int) bool               { return false }
func interruptExecution(*exec.Cmd, <-chan error) bool { return false }
func lockContended(error) bool                        { return false }
func startProcess(*exec.Cmd) error {
	return errors.New("dva ci process supervision is unsupported on this operating system")
}
func cleanupGroup(int)                                    {}
func terminateProcessGroup(int, <-chan error)             {}
func signalCompositionGroup(int)                          {}
func finishCompositionGroup(int, <-chan error, time.Time) {}
