package cirun

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Only the scheduled asynchronous drain may opt in. The proof permits at
// most one run and never travels through the persistent queue.
type idleProof struct {
	mode                string
	until               time.Time
	observationDeadline time.Time
	swap                int64
	writes              uint64
}

// A resumed observation stays inside the original observation window, with
// enough remaining time for a baseline and a complete minute of idle data.
func idleRefreshDeadline(now, originalDeadline time.Time) (time.Time, bool) {
	deadline := now.Add(90 * time.Second)
	if originalDeadline.Before(deadline) {
		deadline = originalDeadline
	}
	return deadline, !originalDeadline.IsZero() && deadline.Sub(now) >= 65*time.Second
}

func idleEligible(r QueueRequestRecord, now time.Time) bool {
	e := r.EffectiveEstimate()
	// Before 24h only opted-in branches and targets qualify.
	purpose := r.QueuePurpose == "user" || r.QueuePurpose == "required"
	if r.QueuePurpose == "optional" {
		purpose = overdueIdle(r, now) || r.QueuePolicy == "latest-pending" && r.SupersedeBranch != "" && r.QueueSeries == "" &&
			!r.Fresh && r.FirstClaimedAt.IsZero() && now.Sub(r.RequestedAt) >= time.Hour &&
			r.ReplacementRetentionReason() == "requires_pair_verification"
	}
	return r.State == RequestPending && purpose &&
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
	err     error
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

func readIdle(ctx context.Context, r io.Reader, points chan<- idlePoint) error {
	scan := bufio.NewScanner(r)
	const head = "cpu load average"
	const columns = "us sy id 1m 5m 15m"
	next := func() string { return strings.Join(strings.Fields(scan.Text()), " ") }
	if !scan.Scan() {
		return scan.Err()
	}
	if next() != head {
		return errors.New("invalid idle header")
	}
	if !scan.Scan() {
		return scan.Err()
	}
	if next() != columns {
		return errors.New("invalid idle columns")
	}
	if !scan.Scan() {
		return scan.Err()
	}
	cumulative := next()
	prefix := head + "\n" + columns + "\n" + cumulative + "\n"
	first := true
	for {
		row := next()
		if !first && row == head {
			if !scan.Scan() {
				return scan.Err()
			}
			if next() != columns {
				return errors.New("invalid idle columns")
			}
			if !scan.Scan() {
				return scan.Err()
			}
			row = next()
		}
		idle, ok := intervalIdle(prefix + row + "\n" + row)
		if !ok {
			return errors.New("invalid idle sample")
		}
		if first {
			idle = -1
			first = false
		} // Baseline only, never a qualifying interval.
		select {
		case points <- idlePoint{at: time.Now(), percent: idle}:
		case <-ctx.Done():
			return ctx.Err()
		}
		if !scan.Scan() {
			return scan.Err()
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
	err = readIdle(probe, pipe, points)
	if err != nil && probe.Err() == nil {
		select {
		case points <- idlePoint{at: time.Now(), err: err}:
		case <-probe.Done():
		}
	}
	cancel()
	_ = cmd.Wait()
}

var beginIdle = (*drainer).startIdle

// A high swap balance can persist long after pressure subsides. It warrants
// observation even at low CPU load, never admission from a single sample.
func (d *drainer) observeSwapIdle(mode string, now time.Time, records []QueueRequestRecord) bool {
	return (mode == modeLoad || mode == modeOpen || d.sched.focusAdmission(mode)) &&
		d.host.Err == nil && d.host.SwapUsed >= d.sched.Load.MaxSwapUsedBytes &&
		d.idleTarget(records, now)
}

func (d *drainer) idleEnabled() bool {
	return os.Getenv("DVA_QUEUE_AGED_IDLE") == "1" && d.sched.asyncDrain &&
		d.policy.MaxHeavy == 1 && d.sched.FocusHeavyWorkers > 0 && d.sched.FocusHeavyWorkers <= 2
}

func (d *drainer) startIdle(ctx context.Context, mode string, now time.Time, records []QueueRequestRecord) (*idleProof, <-chan idlePoint) {
	if runtime.GOOS != "darwin" || !d.idleEnabled() {
		return nil, nil
	}
	if !d.observeSwapIdle(mode, now, records) && (!d.idleTarget(records, now) || !d.canRecheckLoad(now, d.host, records)) {
		return nil, nil
	}
	if d.host.pressureReason == nil || d.host.pressureReason() != "" || d.host.CPUs < 4 ||
		d.host.Load5 < 0 || math.IsNaN(d.host.Load5) || math.IsInf(d.host.Load5, 0) {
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
var errIdleProofTTL = errors.New("idle proof expired")
var errIdleBusy = errors.New("CPU idle outside 50-100%")
var idleReadCounters = idleCounters
var idleReadCPU = probeIdle

func (p *idleProof) healthy(ctx context.Context, h HostSample) bool {
	return p.healthReason(ctx, h) == ""
}

func (p *idleProof) healthReason(ctx context.Context, h HostSample) string {
	switch {
	case h.Err != nil:
		return "host sample unavailable"
	case h.CPUs < 4 || h.Load5 < 0 || math.IsNaN(h.Load5) || math.IsInf(h.Load5, 0):
		return "invalid host CPU sample"
	case h.SwapUsed < 0:
		return "swap sample unavailable"
	case h.SwapUsed > p.swap:
		return "swap usage increased"
	case h.pressureReason == nil:
		return "pressure probe unavailable"
	}
	if reason := h.pressureReason(); reason != "" {
		return "host pressure: " + reason
	}
	writes, ok := idleReadCounters(ctx, h.SwapUsed)
	p.swap = h.SwapUsed
	switch {
	case !ok:
		return "swapout or device probe unavailable"
	case writes != p.writes:
		return "swapout count changed"
	case ctx.Err() != nil:
		return "probe deadline or cancellation"
	default:
		return ""
	}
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
	reason := ""
	switch {
	case !ok:
		reason = "CPU idle probe unavailable"
	case idle >= 0 && idle < 50 && probe.Err() == nil && h.Err == nil && d.sched.ModeAt(queueNow()) == p.mode:
		// A measured dip invalidates the proof. Only preclaim callers may
		// request another full observation within the original deadline.
		p.until = time.Time{}
		h.Err = fmt.Errorf("%w: %w: %d%%", errIdleExpired, errIdleBusy, idle)
		return h
	case idle < 50 || idle > 100:
		reason = fmt.Sprintf("CPU idle outside 50-100%%: %d%%", idle)
	default:
		reason = p.healthReason(probe, h)
		if reason == "" && !queueNow().Before(p.until) {
			reason = "idle proof expired"
		} else if reason == "" && d.sched.ModeAt(queueNow()) != p.mode {
			reason = "schedule mode changed"
		}
	}
	if reason == "" {
		h.idleMode = p.mode
	} else {
		p.until = time.Time{}
		if reason == "idle proof expired" {
			h.Err = fmt.Errorf("%w: %w", errIdleExpired, errIdleProofTTL)
		} else {
			h.Err = fmt.Errorf("%w: %s", errIdleExpired, reason)
		}
	}
	return h
}
