package cirun

import (
	"bufio"
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Only the scheduled asynchronous drain may opt in. The proof is consumed
// by one candidate and never travels through the persistent queue.
type idleProof struct {
	mode   string
	until  time.Time
	swap   int64
	writes uint64
}

func idleEligible(r QueueRequestRecord, now time.Time) bool {
	e := r.EffectiveEstimate()
	return r.State == RequestPending && (r.QueuePurpose == "user" || r.QueuePurpose == "required") &&
		r.FederationScope == "" && r.Attempts == 0 && r.RetryQueuedAt.IsZero() && !r.RequestedAt.IsZero() &&
		now.Sub(r.RequestedAt) >= 30*time.Minute && !queueDebounceUntil(r).After(now) &&
		e.Class == "heavy" && e.Timeout != "" && e.WaitTimeout != ""
}

func (d *drainer) idleTarget(records []QueueRequestRecord, now time.Time) bool {
	for _, r := range records {
		if !d.excluded[r.ID] && idleEligible(r, now) {
			return true
		}
	}
	return false
}

func idleCounters(ctx context.Context, used int64) (uint64, bool) {
	sample, err := sampleDevicePressure(ctx)
	if err != nil || sample.memoryLevel != 0 || !sample.swapKnown || used < 0 || sample.swapUsed > uint64(used) || sample.diskFree < 30<<30 {
		return 0, false
	}
	if reason, _ := classifyDevicePressure(sample); reason != "" {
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

// A single iostat process spans the bounded recovery, including any
// extension. Darwin repeats its two header lines after twenty rows.
type idlePoint struct {
	at      time.Time
	percent int
}

type idleWindow struct {
	previous, start time.Time
	count           int
}

func (w *idleWindow) add(point idlePoint) bool {
	prev := w.previous
	w.previous = point.at
	gap := point.at.Sub(prev)
	wall := point.at.UnixMilli() - prev.UnixMilli()
	if prev.IsZero() || gap < 4500*time.Millisecond || gap > 6*time.Second || wall < 4500 || wall > 6000 || point.percent < 50 || point.percent > 100 {
		w.count = 0
		return false
	}
	if w.count == 0 {
		w.start = prev
	}
	w.count++
	return w.count >= 12 && point.at.Sub(w.start) >= time.Minute && point.at.UnixMilli()-w.start.UnixMilli() >= 60000
}

func readIdle(ctx context.Context, r io.Reader, points chan<- idlePoint) {
	scan := bufio.NewScanner(r)
	const head = "cpu load average"
	const columns = "us sy id 1m 5m 15m"
	next := func() string { return strings.Join(strings.Fields(scan.Text()), " ") }
	if !scan.Scan() || next() != head || !scan.Scan() || next() != columns || !scan.Scan() {
		return
	}
	cumulative := next()
	prefix := head + "\n" + columns + "\n" + cumulative + "\n"
	first := true
	for {
		row := next()
		if !first && row == head {
			if !scan.Scan() || next() != columns || !scan.Scan() {
				return
			}
			row = next()
		}
		idle, ok := intervalIdle(prefix + row + "\n" + row)
		if !ok {
			return
		}
		if first {
			idle = -1
			first = false
		} // Baseline only, never a qualifying interval.
		select {
		case points <- idlePoint{time.Now(), idle}:
		case <-ctx.Done():
			return
		}
		if !scan.Scan() {
			return
		}
	}
}

func streamIdle(ctx context.Context, points chan<- idlePoint) {
	defer close(points)
	probe, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(probe, "/usr/sbin/iostat", "-n", "0", "-w", "5", "-c", "121")
	cmd.Env = []string{"LC_ALL=C"}
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return
	}
	readIdle(probe, pipe, points)
	cancel()
	_ = cmd.Wait()
}

var beginIdle = (*drainer).startIdle

func (d *drainer) startIdle(ctx context.Context, mode string, now time.Time, records []QueueRequestRecord) (*idleProof, <-chan idlePoint) {
	if runtime.GOOS != "darwin" || os.Getenv("DVA_QUEUE_AGED_IDLE") != "1" || !d.sched.asyncDrain ||
		(mode != modeLoad && mode != modeFocus) || d.policy.MaxHeavy != 1 || d.sched.FocusHeavyWorkers < 1 || d.sched.FocusHeavyWorkers > 2 ||
		!d.idleTarget(records, now) || !d.canRecheckLoad(now, d.host, records) {
		return nil, nil
	}
	writes, ok := idleCounters(ctx, d.host.SwapUsed)
	if !ok {
		return nil, nil
	}
	done := make(chan idlePoint)
	go streamIdle(ctx, done)
	return &idleProof{mode: mode, swap: d.host.SwapUsed, writes: writes}, done
}

var errIdleExpired = errors.New("idle recovery evidence expired or unavailable")
var idleReadCounters = idleCounters
var idleReadCPU = probeIdle

func (p *idleProof) healthy(ctx context.Context, s *Schedule, h HostSample) bool {
	if h.Err != nil || h.CPUs < 4 || h.Load5 < 0 || math.IsNaN(h.Load5) || math.IsInf(h.Load5, 0) ||
		h.SwapUsed < 0 || h.SwapUsed > p.swap || h.SwapUsed >= s.Load.MaxSwapUsedBytes || h.pressureReason == nil || h.pressureReason() != "" {
		return false
	}
	writes, ok := idleReadCounters(ctx, h.SwapUsed)
	p.swap = h.SwapUsed
	return ok && writes == p.writes && ctx.Err() == nil
}

func (d *drainer) candidateHost(ctx context.Context) HostSample {
	p := d.activeIdle
	if p == nil {
		return d.liveSample(ctx)
	}
	probe, cancel := context.WithTimeout(ctx, idleProbeTimeout)
	defer cancel()
	idle, ok := idleReadCPU(probe)
	h := d.liveSample(ctx)
	if ok && idle >= 50 && idle <= 100 && p.healthy(probe, d.sched, h) && queueNow().Before(p.until) && d.sched.ModeAt(queueNow()) == p.mode {
		h.idleMode = p.mode
	} else {
		p.until = time.Time{}
		h.Err = errIdleExpired
	}
	return h
}
