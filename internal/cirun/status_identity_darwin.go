package cirun

import (
	"os"
	"syscall"
)

func receiptIdentity(info os.FileInfo) string {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() {
		return ""
	}
	return fileIdentity(info, uint64(st.Dev), st.Ino, int64(st.Ctimespec.Sec), int64(st.Ctimespec.Nsec))
}
