//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package cirun

import "os"

type WaitReporter struct{}

func PrepareWaitReporter() *WaitReporter { _ = os.Unsetenv("DVA_CI_WAIT_FD"); return nil }
func (*WaitReporter) begin()             {}
func (*WaitReporter) end()               {}
func (*WaitReporter) Close()             {}
