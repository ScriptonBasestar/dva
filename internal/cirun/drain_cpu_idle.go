package cirun

import (
	"context"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const idleProbeTimeout = 4 * time.Second

// Only an aged load hold can earn a second load5 interval. Idle CPU
// never substitutes for the load gate or either stable host sample.
func observationBudget(ctx context.Context, base, available time.Duration, cpus, share int, probe func(context.Context) (int, bool)) time.Duration {
	if base != 5*time.Minute || available <= base || cpus < 1 || share < 1 || ctx.Err() != nil {
		return min(base, available)
	}
	probeCtx, cancel := context.WithTimeout(ctx, idleProbeTimeout)
	defer cancel()
	idle, ok := probe(probeCtx)
	if ok && probeCtx.Err() == nil && idle <= 100 && idle*cpus >= 100*share {
		return min(2*base, available)
	}
	return base
}

func probeIdle(ctx context.Context) (int, bool) {
	if runtime.GOOS != "darwin" {
		return 0, false
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/iostat", "-n", "0", "-w", "1", "-c", "3")
	cmd.Env = []string{"LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		return 0, false
	}
	return intervalIdle(string(out))
}

func intervalIdle(out string) (int, bool) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 5 || strings.Join(strings.Fields(lines[0]), " ") != "cpu load average" ||
		strings.Join(strings.Fields(lines[1]), " ") != "us sy id 1m 5m 15m" {
		return 0, false
	}
	minimum := 100
	for i, line := range lines[2:] {
		fields := strings.Fields(line)
		if len(fields) != 6 {
			return 0, false
		}
		sum := 0
		for j, f := range fields[:3] {
			n, err := strconv.ParseUint(f, 10, 8)
			if err != nil || n > 100 {
				return 0, false
			}
			sum += int(n)
			if i > 0 && j == 2 {
				minimum = min(minimum, int(n))
			} // First row is cumulative.
		}
		if sum < 99 || sum > 101 {
			return 0, false
		}
		for _, f := range fields[3:] {
			n, err := strconv.ParseFloat(f, 64)
			if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
				return 0, false
			}
		}
	}
	return minimum, true
}
