package cirun

import (
	"context"
	"math"
	"os/exec"
	"runtime"
	"time"
)

// calmWindow proves that the swap in use is left over from earlier pressure.
// Used swap shrinks only when its pages are read back or freed, so the balance
// can stay above the ceiling for hours on an idle host. A cumulative swapout
// counter that does not move shows that memory is not short now.
//
// The counter covers the time between samples too, so a long admission wait
// needs no gap limit: any write in between changes it and resets the window.
type calmWindow struct {
	start  time.Time
	last   time.Time
	mode   string
	count  int
	used   int64
	writes uint64
}

var calmProbe = calmSwapouts

// Only darwin exposes the counter this reads. Elsewhere the ceiling holds.
// The disk floor is the device pressure one, not the larger reserve that the
// idle and warning paths ask for: those admit work over a CPU or a memory
// refusal, while this path keeps both.
func calmSwapouts(ctx context.Context, used int64) (uint64, bool) {
	if runtime.GOOS != "darwin" || used < 0 {
		return 0, false
	}
	sample, err := sampleDevicePressure(ctx)
	if err != nil || sample.memoryLevel != 0 || !sample.swapKnown || sample.swapUsed > uint64(used) {
		return 0, false
	}
	if reason, _ := classifyDevicePressure(sample); reason != "" {
		return 0, false
	}
	return readSwapouts(ctx)
}

// readSwapouts returns the swapout count since boot.
func readSwapouts(ctx context.Context) (uint64, bool) {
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

func (s *Schedule) calmCandidate(h HostSample) bool {
	return s.asyncDrain && s.Load.AllowHeavySwapRecovery && pressureSupported() &&
		h.Err == nil && h.SwapUsed >= s.Load.MaxSwapUsedBytes && h.CPUs >= 1 &&
		!math.IsNaN(h.Load5) && !math.IsInf(h.Load5, 0) && h.Load5 >= 0 &&
		h.pressureReason != nil && h.pressureReason() == ""
}

func (w *calmWindow) observe(ctx context.Context, s *Schedule, now time.Time, h HostSample) bool {
	if !s.calmCandidate(h) {
		*w = calmWindow{}
		return false
	}
	writes, ok := calmProbe(ctx, h.SwapUsed)
	if !ok || ctx.Err() != nil {
		*w = calmWindow{}
		return false
	}
	mode := s.ModeAt(now)
	if w.count == 0 || w.mode != mode || now.Before(w.last) || writes != w.writes || h.SwapUsed > w.used {
		*w = calmWindow{start: now, mode: mode, writes: writes}
	}
	w.count++
	w.last, w.used = now, h.SwapUsed
	return w.count >= 3 && now.Sub(w.start) >= 20*time.Second
}
