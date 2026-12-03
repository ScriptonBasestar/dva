//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"os"
	"syscall"
)

func staticFileOwned(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Getuid())
}
