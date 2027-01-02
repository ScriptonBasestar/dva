//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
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
	file      *os.File
	start     time.Time
	admission *os.File
	writeErr  error
}

// RequireAdmission binds the two private pipes before loading project inputs.
func (w *WaitReporter) RequireAdmission() error {
	value := os.Getenv("DVA_CI_ADMISSION_FD")
	if err := os.Unsetenv("DVA_CI_ADMISSION_FD"); err != nil {
		return err
	}
	if value != "6" || !isWaitPipe(6) {
		return errors.New("supervised admission requires a pipe on FD6")
	}
	syscall.CloseOnExec(6)
	if w == nil || w.file == nil {
		return errors.New("supervised admission requires a wait pipe on FD5")
	}
	for fd, mode := range map[int]int{5: unix.O_WRONLY, 6: unix.O_RDONLY} {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != nil || flags&unix.O_ACCMODE != mode {
			return fmt.Errorf("invalid supervisor pipe direction on FD%d", fd)
		}
		// Never block on a full wait pipe or an unresponsive supervisor.
		if err := unix.SetNonblock(fd, true); err != nil {
			return err
		}
	}
	w.admission = os.NewFile(6, "ci-admission-deadline")
	return nil
}

func (w *WaitReporter) emit(message string) {
	if w.admission == nil {
		_, _ = io.WriteString(w.file, message)
		return
	}
	n, err := unix.Write(int(w.file.Fd()), []byte(message))
	if err == nil && n != len(message) {
		err = io.ErrShortWrite
	}
	w.writeErr = errors.Join(w.writeErr, err)
}

func (w *WaitReporter) begin() {
	if w == nil || w.file == nil {
		return
	}
	w.start = time.Now()
	w.emit("wait-v1\n")
}

func (w *WaitReporter) end() {
	if w == nil || w.file == nil {
		return
	}
	if !w.start.IsZero() {
		w.emit(fmt.Sprintf("end-v1 %d\n", max(time.Since(w.start).Nanoseconds(), 1)))
	}
	w.writeErr = errors.Join(w.writeErr, w.file.Close())
	w.file = nil
}

func (w *WaitReporter) Close() {
	w.end()
	if w != nil && w.admission != nil {
		_ = w.admission.Close()
	}
}

var admissionFrame = regexp.MustCompile(`^deadline-v2 [0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])\n$`)

// Finish the wait interval before reading. EOF distinguishes one complete
// grant from a truncated, repeated or still-open stream.
func (w *WaitReporter) admit(ctx context.Context) (time.Time, error) {
	w.end()
	if w == nil || w.admission == nil {
		return time.Time{}, nil
	}
	defer func() { _ = w.admission.Close() }()
	if w.start.IsZero() {
		return time.Time{}, errors.New("supervised admission requires a wait interval")
	}
	if w.writeErr != nil {
		return time.Time{}, fmt.Errorf("supervised admission wait report failed: %w", w.writeErr)
	}
	limit := time.Now().Add(5 * time.Second)
	if deadline, ok := ctx.Deadline(); ok && deadline.Before(limit) {
		limit = deadline
	}
	if err := w.admission.SetReadDeadline(limit); err != nil {
		return time.Time{}, err
	}
	stop := context.AfterFunc(ctx, func() { _ = w.admission.Close() })
	defer stop()
	data, err := io.ReadAll(io.LimitReader(w.admission, 96))
	if cause := context.Cause(ctx); cause != nil {
		return time.Time{}, cause
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return time.Time{}, fmt.Errorf("read supervised admission deadline: %w", context.DeadlineExceeded)
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("read supervised admission deadline: %w", err)
	}
	if !admissionFrame.Match(data) {
		return time.Time{}, errors.New("invalid supervised admission deadline frame")
	}
	value := strings.TrimSuffix(strings.TrimPrefix(string(data), "deadline-v2 "), "\n")
	deadline, err := time.Parse(time.RFC3339Nano, value)
	if err != nil || !time.Now().Before(deadline) {
		return time.Time{}, errors.New("invalid or expired supervised admission deadline")
	}
	return deadline, nil
}
