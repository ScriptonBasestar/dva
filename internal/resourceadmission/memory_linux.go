//go:build linux

package resourceadmission

import "golang.org/x/sys/unix"

// totalMemory returns the installed bytes, or 0 when unknown.
func totalMemory() uint64 {
	var info unix.Sysinfo_t
	if err := unix.Sysinfo(&info); err != nil {
		return 0
	}
	return uint64(info.Totalram) * uint64(info.Unit) //nolint:unconvert // Totalram is 32-bit on some platforms.
}
