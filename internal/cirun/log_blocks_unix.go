//go:build darwin || linux

package cirun

import (
	"os"
	"syscall"
)

func logAllocated(info os.FileInfo) (int64, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Blocks < 0 {
		return 0, false
	}
	return int64(st.Blocks) * 512, true
}
