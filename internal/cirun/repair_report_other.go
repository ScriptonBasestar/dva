//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package cirun

import "os"

func PrepareRepairReporter() *os.File {
	_ = os.Unsetenv("DVA_CI_REPAIR_FD")
	return nil
}
