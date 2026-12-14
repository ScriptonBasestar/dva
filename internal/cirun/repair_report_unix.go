//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"os"
	"syscall"
)

// PrepareRepairReporter claims the private supervisor pipe before any steps.
func PrepareRepairReporter() *os.File {
	value := os.Getenv("DVA_CI_REPAIR_FD")
	_ = os.Unsetenv("DVA_CI_REPAIR_FD")
	if value != "6" || !isWaitPipe(6) {
		return nil
	}
	syscall.CloseOnExec(6)
	return os.NewFile(6, "ci-repair-observer")
}
