//go:build darwin

package resourceadmission

import "golang.org/x/sys/unix"

// totalMemory returns the installed bytes, or 0 when unknown.
func totalMemory() uint64 {
	bytes, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return bytes
}
