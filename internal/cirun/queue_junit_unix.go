//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"os"
	"syscall"
)

func openJUnit(root *os.Root, name string) (*os.File, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && info.Mode().IsRegular() && fileOwned(info) && info.Sys().(*syscall.Stat_t).Nlink == 1 {
		return f, nil
	}
	_ = f.Close()
	return nil, os.ErrInvalid
}
