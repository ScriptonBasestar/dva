//go:build darwin

package cirun

import (
	"context"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func sampleDevicePressure(ctx context.Context) (devicePressureSample, error) {
	if err := ctx.Err(); err != nil {
		return devicePressureSample{}, err
	}
	memory, err := readMemoryPressure()
	if err != nil {
		return devicePressureSample{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return devicePressureSample{}, err
	}
	var disk unix.Statfs_t
	if err := unix.Statfs(home, &disk); err != nil {
		return devicePressureSample{}, fmt.Errorf("disk headroom: %w", err)
	}
	sample := devicePressureSample{memoryLevel: memory, diskFree: disk.Bavail * uint64(disk.Bsize)}
	// kern.proc.all is one bounded sysctl query rather than a process-spawning
	// shell pipeline. Unavailable optional metrics do not hold admission forever.
	if processes, err := unix.SysctlRaw("kern.proc.all"); err == nil && len(processes)%unix.SizeofKinfoProc == 0 {
		if limit, err := unix.SysctlUint32("kern.maxproc"); err == nil && limit > 0 {
			sample.processes, sample.processLimit = uint64(len(processes)/unix.SizeofKinfoProc), uint64(limit)
		}
	}
	if _, used, err := readHostLoad(); err == nil && used >= 0 {
		sample.swapUsed, sample.swapKnown = uint64(used), true
	}
	return sample, nil
}

func readMemoryPressure() (int, error) {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return 0, fmt.Errorf("memory pressure: %w", err)
	}
	// Darwin reports normal=1, warning=2 and critical=4.
	var memory int
	switch level {
	case 1:
	case 2:
		memory = 1
	case 4:
		memory = 2
	default:
		return 0, fmt.Errorf("unknown memory pressure level %d", level)
	}
	return memory, nil
}
