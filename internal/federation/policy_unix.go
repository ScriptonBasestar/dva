//go:build darwin || linux || freebsd || netbsd || openbsd

package federation

import (
	"errors"
	"os"
	"syscall"
)

func openOperatorFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) || !info.Mode().IsRegular() || (info.Mode().Perm() != 0600 && info.Mode().Perm() != 0400) {
		_ = file.Close()
		return nil, errors.New("federation input must be a current-user-owned private regular file (0400 or 0600)")
	}
	return file, nil
}
