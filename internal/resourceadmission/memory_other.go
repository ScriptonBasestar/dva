//go:build !darwin && !linux

package resourceadmission

// totalMemory returns 0: the installed bytes are unknown here.
func totalMemory() uint64 { return 0 }
