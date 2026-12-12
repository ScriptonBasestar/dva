//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"fmt"
	"os"
	"syscall"
	"time"
)

// PrepareWaitReporter consumes the supervisor's pipe before child processes.
func PrepareWaitReporter() *WaitReporter {
	value := os.Getenv("DVA_CI_WAIT_FD")
	_ = os.Unsetenv("DVA_CI_WAIT_FD")
	if value != "5" {
		return nil
	}
	if !isWaitPipe(5) {
		return nil
	}
	syscall.CloseOnExec(5)
	return &WaitReporter{file: os.NewFile(5, "ci-wait-observer")}
}

func isWaitPipe(fd int) bool {
	var info syscall.Stat_t
	return syscall.Fstat(fd, &info) == nil && info.Mode&syscall.S_IFMT == syscall.S_IFIFO
}

type WaitReporter struct {
	file  *os.File
	start time.Time
}

func (w *WaitReporter) begin() {
	if w == nil || w.file == nil {
		return
	}
	w.start = time.Now()
	_, _ = fmt.Fprintln(w.file, "wait-v1")
}

func (w *WaitReporter) end() {
	if w == nil || w.file == nil {
		return
	}
	if !w.start.IsZero() {
		_, _ = fmt.Fprintf(w.file, "end-v1 %d\n", max(time.Since(w.start).Nanoseconds(), 1))
	}
	_ = w.file.Close()
	w.file = nil
}

func (w *WaitReporter) Close() { w.end() }
