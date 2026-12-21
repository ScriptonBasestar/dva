//go:build linux

package cirun

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

func sampleDevicePressure(ctx context.Context) (devicePressureSample, error) {
	if err := ctx.Err(); err != nil {
		return devicePressureSample{}, err
	}
	level, err := readMemoryPressure()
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
	sample := devicePressureSample{memoryLevel: level, diskFree: disk.Bavail * uint64(disk.Bsize)}
	// loadavg reports system threads, matching the host-wide threads-max limit.
	if load, err := os.ReadFile("/proc/loadavg"); err == nil {
		if limit, err := os.ReadFile("/proc/sys/kernel/threads-max"); err == nil {
			sample.processes, sample.processLimit = linuxThreadHeadroom(string(load), string(limit))
		}
	}
	if _, used, err := readHostLoad(); err == nil && used >= 0 {
		sample.swapUsed, sample.swapKnown = uint64(used), true
	}
	return sample, nil
}

func linuxThreadHeadroom(load, limit string) (uint64, uint64) {
	fields := strings.Fields(load)
	if len(fields) < 4 {
		return 0, 0
	}
	_, total, ok := strings.Cut(fields[3], "/")
	count, err := strconv.ParseUint(total, 10, 64)
	if !ok || err != nil {
		return 0, 0
	}
	max, err := strconv.ParseUint(strings.TrimSpace(limit), 10, 64)
	if err != nil || max == 0 {
		return 0, 0
	}
	return count, max
}

func linuxMemoryAvailable(data string) (uint64, uint64, error) {
	values := map[string]uint64{}
	for line := range strings.SplitSeq(data, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || (fields[0] != "MemTotal:" && fields[0] != "MemAvailable:") {
			continue
		}
		n, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil || fields[2] != "kB" {
			return 0, 0, fmt.Errorf("invalid %s", fields[0])
		}
		values[fields[0]] = n
	}
	total, ok := values["MemTotal:"]
	available, present := values["MemAvailable:"]
	if !ok || !present || total == 0 || available > total {
		return 0, 0, fmt.Errorf("invalid memory availability")
	}
	return total, available, nil
}

func readMemoryPressure() (int, error) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, err
	}
	total, available, err := linuxMemoryAvailable(string(data))
	if err != nil {
		return 0, err
	}
	level := 0
	if available*100/total < 5 {
		level = 2
	} else if available*100/total < 10 {
		level = 1
	}
	return level, nil
}
