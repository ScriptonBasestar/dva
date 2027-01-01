package cirun

import (
	"context"
	"math"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// Only the live drain creates this observer. It cannot supply an idleProof,
// mutate the admission swap tracker, or feed a result back into scheduling.
type drainObserver struct {
	store   RequestStore
	digest  string
	policy  resourceadmission.Policy
	parent  atomic.Pointer[shadowParent]
	events  chan resourceadmission.DrainEvent
	dropped atomic.Uint64
}

// Use the existing sample and gate. Never invoke the live pressure probe again.
func (d *drainer) observeWindow(at time.Time, gate GateDecision) {
	if d.observer == nil {
		return
	}
	h, s := d.host, d.sched
	if h.Err != nil || h.CPUs < 1 || h.Load5 < 0 || math.IsNaN(h.Load5) || math.IsInf(h.Load5, 0) {
		d.observer.dropped.Add(1)
		return
	}
	w := &resourceadmission.DrainWindow{At: at.UTC(), Mode: gate.Mode, Start: gate.Start, Load: h.Load5, CPUs: h.CPUs, LightLimit: s.Load.lightLimit(), HeavyLimit: s.Load.MaxLoad5PerCPU, FocusHeavy: s.focusAdmission(gate.Mode), NextFocus: s.NextFocusStart(at).UTC(), Grace: s.grace}
	select {
	case d.observer.events <- resourceadmission.DrainEvent{At: w.At, Window: w}:
	default:
		d.observer.dropped.Add(1)
	}
}

func (d *drainer) observeLight(reason, parent, candidate string) {
	if d.observer == nil {
		return
	}
	path := "drain"
	if d.stageLease != nil {
		path = "stage"
	} else if d.companionOf != "" {
		path = "companion"
	}
	e := resourceadmission.DrainEvent{At: time.Now().UTC(), Reason: reason, Parent: parent, Candidate: candidate, Path: path}
	select {
	case d.observer.events <- e:
	default:
		d.observer.dropped.Add(1)
	}
}

func (d *drainer) startObserver(ctx context.Context) func() {
	o := &drainObserver{store: d.paths.Store, digest: d.digest, policy: d.policy, events: make(chan resourceadmission.DrainEvent, 128)}
	d.observer = o
	probe, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		o.run(probe, d.paths.Claims, d.sched)
	}()
	return func() {
		cancel()
		close(o.events)
		<-done
		if n := o.dropped.Load(); n > 0 {
			d.warnf("resource observations unavailable: %d", n)
		}
	}
}

func (o *drainObserver) run(ctx context.Context, dir string, s *Schedule) {
	// Keep events immediate. Periodic samples can lag by one flush interval
	// and only the pending batch can be lost on an abrupt process exit.
	var samples resourceadmission.DrainSamples
	flush := func() { o.dropped.Add(uint64(samples.Flush(dir))) }
	defer flush()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	save := func(e resourceadmission.DrainEvent) {
		if err := resourceadmission.RecordDrain(dir, e, nil); err != nil {
			o.dropped.Add(1)
		}
	}
	var points chan idlePoint
	start := func() {
		points = make(chan idlePoint, 2)
		go streamIdle(ctx, points)
	}
	if runtime.GOOS == "darwin" {
		start()
	}
	var window shadowWindow
	var growth swapGrowthTracker
	count := 0
	for {
		select {
		case <-ticker.C:
			flush()
		case <-ctx.Done():
			if points != nil {
				for range points {
				}
			}
			for e := range o.events {
				save(e)
			}
			return
		case e, open := <-o.events:
			if !open {
				if points != nil {
					for range points {
					}
				}
				return
			}
			save(e)
		case p, ok := <-points:
			if !ok {
				points = nil
				if ctx.Err() == nil && count >= 121 {
					count = 0
					window = shadowWindow{}
					start()
				} else if ctx.Err() == nil {
					save(resourceadmission.DrainEvent{At: time.Now().UTC(), Reason: "idle_unavailable"})
				}
				continue
			}
			count++
			if p.err != nil || p.percent < 0 {
				window = shadowWindow{previous: p.at}
				continue
			}
			host := SampleHost()
			// Never call the live sample's pressure closure: it updates the real swap baseline.
			raw, err := sampleDevicePressure(ctx)
			reason, _ := classifyDevicePressure(raw)
			if err != nil || !raw.swapKnown || growth.observe(p.at, raw.swapUsed) {
				reason = "unavailable"
			}
			host.pressureReason = func() string { return reason }
			sample := window.compare(s, p, host)
			if err == nil {
				sample.Memory = &raw.memoryLevel
				if raw.swapKnown {
					sample.Swap = &raw.swapUsed
				}
			}
			if sample.Shadow == "would_start" {
				sample.Eligible = o.shadowCount(ctx, p.at, host, s, dir)
			}
			o.dropped.Add(uint64(samples.Add(dir, sample)))
		}
	}
}

type shadowWindow struct {
	previous, start time.Time
	intervals       int
}

func (w *shadowWindow) compare(s *Schedule, p idlePoint, h HostSample) resourceadmission.IdleSample {
	now := p.at
	r := resourceadmission.IdleSample{At: now.UTC(), Idle: p.percent, Load: h.Load5, Limit: float64(h.CPUs) * s.Load.lightLimit(), Current: "unknown", Shadow: "unknown"}
	prev := w.previous
	w.previous = now
	gap := now.Sub(prev)
	wall := now.UnixMilli() - prev.UnixMilli()
	if h.Err != nil || h.CPUs < 1 || h.SwapUsed < 0 || h.Load5 < 0 || math.IsNaN(h.Load5) || math.IsInf(h.Load5, 0) || p.err != nil || p.percent < 0 || p.percent > 100 {
		r.Load = 0
		w.intervals = 0
		return r
	}
	gate := HostGate(s, now, h)
	r.Current = "hold"
	if gate.Start {
		r.Current = "start"
	} else if gate.preclaimHold == holdCPULoad {
		r.Current = "load"
	}
	r.Shadow = r.Current
	if prev.IsZero() || gap < 4500*time.Millisecond || gap > 6*time.Second || wall < 4500 || wall > 6000 || p.percent < 40 || gate.Mode != modeLoad || h.SwapUsed >= s.Load.MaxSwapUsedBytes || h.pressureReason == nil || h.pressureReason() != "" {
		w.intervals = 0
		return r
	}
	if w.intervals == 0 {
		w.start = prev
	}
	w.intervals++
	if r.Current == "load" && w.intervals >= 6 && now.Sub(w.start) >= 30*time.Second && now.UnixMilli()-w.start.UnixMilli() >= 30000 {
		r.Shadow = "would_start"
	}
	return r
}
