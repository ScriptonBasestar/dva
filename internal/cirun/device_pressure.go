package cirun

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// devicePressure checks current host conditions. Historic swap use alone is
// not pressure: swap can remain allocated after memory demand has subsided.
// Probe failures hold admission instead of silently approving another process.
func devicePressure(ctx context.Context) (reason string, critical bool) {
	sample, err := sampleDevicePressure(ctx)
	if err != nil {
		return fmt.Sprintf("device pressure unavailable: %v", err), false
	}
	reason, critical = classifyDevicePressure(sample)
	if reason != "" && reason != memoryWarning {
		return reason, critical
	}
	if sample.swapKnown && swapGrowth.observe(time.Now(), sample.swapUsed) {
		return "rapidly increasing swap use", false
	}
	return reason, critical
}

const memoryWarning = "memory pressure warning"

type devicePressureSample struct {
	memoryLevel             int // 0 normal, 1 warning, 2 critical
	diskFree                uint64
	processes, processLimit uint64
	swapUsed                uint64
	swapKnown               bool
}

// Each dispatcher process observes its own recent samples. Historical swap
// allocation alone does not indefinitely prevent admission after recovery.
var swapGrowth swapGrowthTracker

type swapGrowthTracker struct {
	mu   sync.Mutex
	at   time.Time
	used uint64
}

func (t *swapGrowthTracker) observe(now time.Time, used uint64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	elapsed := now.Sub(t.at)
	if t.at.IsZero() || elapsed < 0 || elapsed > 2*time.Minute {
		t.at, t.used = now, used
		return false
	}
	if elapsed < 5*time.Second {
		return false
	}
	previous := t.used
	t.at, t.used = now, used
	if used <= previous {
		return false
	}
	// A rise of at least 256 MiB per minute is a temporary admission hold.
	return float64(used-previous)/elapsed.Seconds() >= float64(256*1024*1024)/60
}

// Reserve space for swap and CI temporary files. Process headroom is checked
// when the operating system exposes a host-wide count and limit.
func classifyDevicePressure(s devicePressureSample) (string, bool) {
	const gib = uint64(1024 * 1024 * 1024)
	if s.memoryLevel >= 2 {
		return "critical memory pressure", true
	}
	if s.diskFree < 2*gib {
		return "less than 2 GiB disk space available", true
	}
	if s.processLimit > 0 && s.processes >= s.processLimit-s.processLimit/20 {
		return "less than 5% process headroom", true
	}
	if s.diskFree < 5*gib {
		return "less than 5 GiB disk space available", false
	}
	if s.processLimit > 0 && s.processes >= s.processLimit-s.processLimit/10 {
		return "less than 10% process headroom", false
	}
	if s.memoryLevel == 1 {
		return memoryWarning, false
	}
	return "", false
}
