//go:build darwin

package cirun

import (
	"encoding/binary"
	"errors"
	"fmt"

	"golang.org/x/sys/unix"
)

// readHostLoad reads vm.loadavg (struct loadavg) and vm.swapusage (struct
// xsw_usage) through sysctl.
func readHostLoad() (float64, int64, error) {
	raw, err := unix.SysctlRaw("vm.loadavg")
	if err != nil {
		return 0, 0, fmt.Errorf("sysctl vm.loadavg: %w", err)
	}
	// struct loadavg { fixpt_t ldavg[3]; long fscale; } on 64-bit darwin.
	if len(raw) < 24 {
		return 0, 0, errors.New("sysctl vm.loadavg: short result")
	}
	scale := binary.LittleEndian.Uint64(raw[16:24])
	if scale == 0 {
		return 0, 0, errors.New("sysctl vm.loadavg: zero fscale")
	}
	load5 := float64(binary.LittleEndian.Uint32(raw[4:8])) / float64(scale)
	swap, err := unix.SysctlRaw("vm.swapusage")
	if err != nil {
		return 0, 0, fmt.Errorf("sysctl vm.swapusage: %w", err)
	}
	// struct xsw_usage { u_int64_t xsu_total, xsu_avail, xsu_used; ... }.
	if len(swap) < 24 {
		return 0, 0, errors.New("sysctl vm.swapusage: short result")
	}
	used := binary.LittleEndian.Uint64(swap[16:24])
	if used > 1<<62 {
		return 0, 0, errors.New("sysctl vm.swapusage: implausible value")
	}
	return load5, int64(used), nil
}
