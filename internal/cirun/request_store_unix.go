//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func requestStoreSupported() error { return nil }

// flockTry takes the request store lock without blocking: exclusive for a
// write, shared for a read.
func flockTry(f *os.File, exclusive bool) error {
	if exclusive {
		return tryLock(f)
	}
	return syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
}

func fileOwned(info os.FileInfo) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Uid == uint32(os.Getuid())
}

// openPrivateFile opens an existing request store file without following a
// symlink and accepts only a current-user-owned regular file with mode 0600.
func openPrivateFile(path string, flags int) (*os.File, error) {
	fd, err := syscall.Open(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() || !fileOwned(info) {
		_ = f.Close()
		return nil, errors.New("not a current-user-owned regular file with mode 0600")
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		_ = f.Close()
		return nil, fmt.Errorf("%w: mode %#o", errRecordMode, perm)
	}
	return f, nil
}

// truncatePrivateFile opens path for writing with O_CREAT|O_TRUNC|O_NOFOLLOW
// (not O_EXCL), so a temporary file a dead writer left is overwritten, and
// sets mode 0600 regardless of umask. A symlink is refused.
func truncatePrivateFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_TRUNC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || !fileOwned(info)) {
		err = errors.New("not a current-user-owned regular file")
	}
	if err == nil {
		err = f.Chmod(0o600)
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// createPrivateFile creates a new file with mode 0600 regardless of umask; it
// fails with fs.ErrExist when the name is taken, a symlink included.
func createPrivateFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return f, nil
}
