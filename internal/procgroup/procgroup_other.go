//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package procgroup

import (
	"os"
	"os/exec"
)

// Supported reports whether whole-group termination is available. On this
// operating system only the direct child is terminated; descendants it
// started are not tracked.
const Supported = false

// ControllingTerminal is false here: Configure never moves a command out of
// the terminal foreground group on this operating system.
func ControllingTerminal(*os.File) bool { return false }

// Configure leaves cmd unchanged: process groups are unavailable here.
func Configure(*exec.Cmd) {}

// Start starts cmd without a process group.
func Start(cmd *exec.Cmd) error { return cmd.Start() }

// Signal delivers sig to the leader only.
func Signal(pid int, sig os.Signal) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Signal(sig)
	}
}

// Cleanup is a no-op without process groups.
func Cleanup(int) {}

// Terminate kills the leader and waits for its Wait result.
func Terminate(pid int, waited <-chan error) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
	}
	<-waited //nolint:errcheck // expected killed exit
}
