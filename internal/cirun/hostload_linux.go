//go:build linux

package cirun

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// readHostLoad reads the 5-minute load average from /proc/loadavg and swap use
// as SwapTotal - SwapFree from /proc/meminfo.
func readHostLoad() (float64, int64, error) {
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return 0, 0, err
	}
	fields := strings.Fields(string(raw))
	if len(fields) < 2 {
		return 0, 0, errors.New("/proc/loadavg: unexpected format")
	}
	load5, err := strconv.ParseFloat(fields[1], 64)
	if err != nil {
		return 0, 0, fmt.Errorf("/proc/loadavg: %w", err)
	}
	mem, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, err
	}
	values := map[string]int64{}
	scanner := bufio.NewScanner(bytes.NewReader(mem))
	for scanner.Scan() {
		name, rest, ok := strings.Cut(scanner.Text(), ":")
		if !ok || (name != "SwapTotal" && name != "SwapFree") {
			continue
		}
		f := strings.Fields(rest)
		if len(f) != 2 || f[1] != "kB" {
			return 0, 0, fmt.Errorf("/proc/meminfo %s: unexpected format", name)
		}
		kb, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil || kb < 0 {
			return 0, 0, fmt.Errorf("/proc/meminfo %s: unexpected value", name)
		}
		values[name] = kb * 1024
	}
	total, okTotal := values["SwapTotal"]
	free, okFree := values["SwapFree"]
	if !okTotal || !okFree || free > total {
		return 0, 0, errors.New("/proc/meminfo: swap fields missing or inconsistent")
	}
	return load5, total - free, nil
}
