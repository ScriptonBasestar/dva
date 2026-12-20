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

// Only the real drain's bounded recovery loop may establish this observation.
// It never survives a run or a failed sample. No state is saved in the queue.
type warningWindow struct {
	start, last time.Time
	mode        string
	count       int
	used        int64
	writes      uint64
}

var warningProbe = warningSwapouts

// Net swap usage can fall even as new pages are swapped out. Require the
// cumulative counter as well as disk headroom and a fresh warning reading.
func warningSwapouts(ctx context.Context, used int64) (uint64, bool) {
	if runtime.GOOS != "darwin" {
		return 0, false
	}
	sample, err := sampleDevicePressure(ctx)
	if err != nil || sample.diskFree < 30<<30 || !sample.swapKnown || sample.swapUsed > uint64(used) {
		return 0, false
	}
	if reason, _ := classifyDevicePressure(sample); reason != memoryWarning {
		return 0, false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/vm_stat")
	cmd.Env = []string{"LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil || ctx.Err() != nil {
		return 0, false
	}
	return parseSwapouts(string(out))
}

func parseSwapouts(out string) (uint64, bool) {
	var writes uint64
	found := false
	for line := range strings.SplitSeq(out, "\n") {
		raw, ok := strings.CutPrefix(line, "Swapouts:")
		if !ok {
			continue
		}
		n, ok := strings.CutSuffix(strings.TrimSpace(raw), ".")
		value, err := strconv.ParseUint(n, 10, 64)
		if found || !ok || err != nil {
			return 0, false
		}
		found, writes = true, value
	}
	return writes, found
}

func (s *Schedule) warningCandidate(h HostSample) bool {
	l := s.Load
	if !s.asyncDrain || !l.AllowLightPressureRecovery || l.MaxWarningLightSwapBytes == nil ||
		h.Err != nil || h.SwapUsed < l.MaxSwapUsedBytes || h.SwapUsed >= *l.MaxWarningLightSwapBytes ||
		h.CPUs < 1 || h.Load5 < 0 || math.IsNaN(h.Load5) || math.IsInf(h.Load5, 0) {
		return false
	}
	limit := l.MaxLoad5PerCPU
	if l.MaxLightLoad5PerCPU != nil {
		limit = *l.MaxLightLoad5PerCPU
	}
	return h.Load5/float64(h.CPUs) < limit && h.pressureReason != nil && h.pressureReason() == memoryWarning
}

func (w *warningWindow) observe(ctx context.Context, s *Schedule, now time.Time, h HostSample) bool {
	if !s.warningCandidate(h) {
		*w = warningWindow{}
		return false
	}
	writes, ok := warningProbe(ctx, h.SwapUsed)
	if !ok || ctx.Err() != nil {
		*w = warningWindow{}
		return false
	}
	mode := s.ModeAt(now)
	gap := now.Sub(w.last)
	if w.count == 0 || w.mode != mode || gap < 0 || gap > 2*max(5*time.Second, s.WatchdogPeriod()) ||
		writes != w.writes || h.SwapUsed > w.used {
		*w = warningWindow{start: now, mode: mode, writes: writes}
	}
	w.count++
	w.last, w.used = now, h.SwapUsed
	return w.count >= 3 && now.Sub(w.start) >= 20*time.Second
}

// Every live selection and admission recheck refreshes the proof. Ordinary
// gates continue to apply if it expires, including when pressure clears.
func (d *drainer) liveSample(ctx context.Context) HostSample {
	h := sampleHost()
	if d.warning != nil {
		h.stableWarning = d.warning.observe(ctx, d.sched, queueNow(), h)
		if !h.stableWarning {
			d.warning = nil
		}
	}
	return h
}
