//go:build integration && unix

package integration

import (
	"os/exec"
	"syscall"
)

// Buffering stdout does not prevent opening an inherited /dev/tty.
func isolateSOPSFixtureTerminal(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
