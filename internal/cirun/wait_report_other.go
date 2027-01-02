//go:build !darwin && !linux && !freebsd && !netbsd && !openbsd

package cirun

import (
	"context"
	"errors"
	"os"
	"time"
)

type WaitReporter struct{}

func PrepareWaitReporter() *WaitReporter { _ = os.Unsetenv("DVA_CI_WAIT_FD"); return nil }
func (*WaitReporter) begin()             {}
func (*WaitReporter) end()               {}
func (*WaitReporter) Close()             {}
func (*WaitReporter) RequireAdmission() error {
	_ = os.Unsetenv("DVA_CI_ADMISSION_FD")
	return errors.New("supervised admission is unsupported")
}
func (*WaitReporter) admit(context.Context) (time.Time, error) { return time.Time{}, nil }
