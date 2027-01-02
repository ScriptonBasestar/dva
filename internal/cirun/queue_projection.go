package cirun

import (
	"math"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// QueueProjection compares two schedule filters, never admission decisions.
// A request is counted independently, without subtracting other candidates.
type QueueProjection struct {
	ReservedCores *int                        `json:"reserved_queue_cores"`
	Load5         float64                     `json:"load5"`
	CPUs          int                         `json:"cpus"`
	SwapUsed      int64                       `json:"swap_used_bytes"`
	CoreShare     int                         `json:"queue_core_share"`
	MaxLoad       float64                     `json:"max_load5_per_cpu"`
	MaxLightLoad  float64                     `json:"max_light_load5_per_cpu"`
	Pressure      string                      `json:"pressure"`
	Classes       map[string]*ClassProjection `json:"classes"`
}

type ClassProjection struct {
	Capacity          map[string]int `json:"host_capacity"`
	DefaultCores      int            `json:"default_core_requests"`
	Outcomes          map[string]int `json:"outcomes"`
	OldestWaitSeconds *int64         `json:"oldest_wait_seconds"`
	UnknownWait       int            `json:"unknown_wait"`
	NoRecordedAttempt int            `json:"no_recorded_attempt"`
}

// ProjectQueue reuses the host gate's sample. Outside load windows there is
// no CPU policy to compare. Invalid probes cannot produce positive evidence.
func ProjectQueue(s *Schedule, now time.Time, host HostSample, records []QueueRequestRecord, reserved *int) *QueueProjection {
	if s.ModeAt(now) != modeLoad || host.Err != nil || host.CPUs < 1 || host.SwapUsed < 0 || host.Load5 < 0 || math.IsNaN(host.Load5) || math.IsInf(host.Load5, 0) {
		return nil
	}
	p := &QueueProjection{ReservedCores: reserved, Load5: host.Load5, CPUs: host.CPUs, SwapUsed: host.SwapUsed, CoreShare: resourceadmission.QueueCoreShare(), MaxLoad: s.Load.MaxLoad5PerCPU, Pressure: "unavailable", Classes: map[string]*ClassProjection{}}
	p.MaxLightLoad = s.Load.lightLimit()
	if pressureSupported() && host.pressureReason != nil {
		p.Pressure = "clear"
		if host.pressureReason() != "" {
			p.Pressure = "held_or_unavailable"
		}
	}
	for i := range records {
		rec := &records[i]
		if rec.State != RequestPending {
			continue
		}
		e := rec.EffectiveEstimate()
		class := e.Class
		if class != "light" && class != "heavy" {
			class = "unknown"
		}
		c := p.Classes[class]
		if c == nil {
			c = &ClassProjection{Capacity: map[string]int{}, Outcomes: map[string]int{}}
			p.Classes[class] = c
		}
		if rec.Attempts == 0 {
			c.NoRecordedAttempt++
		}
		since := rec.RequestedAt
		if rec.Attempts > 0 {
			since = rec.RetryQueuedAt
		}
		if since.IsZero() || since.After(now) {
			c.UnknownWait++
		} else {
			age := int64(now.Sub(since) / time.Second)
			if c.OldestWaitSeconds == nil || age > *c.OldestWaitSeconds {
				c.OldestWaitSeconds = &age
			}
		}
		if e.Cores == 0 && class != "unknown" {
			c.DefaultCores++
		}
		switch {
		case rec.timeoutRetryAt(now).After(now):
			c.Outcomes[reasonTimeoutBackoff]++
			c.Capacity[reasonTimeoutBackoff]++
		case class == "unknown" || e.Cores < 0:
			c.Outcomes["unknown"]++
			c.Capacity["unknown"]++
		default:
			cores := resourceadmission.QueueCores(class, e.Cores)
			c.Outcomes[p.compare(s, now, host, e, cores)]++
			c.Capacity[p.capacity(s, now, host, e, cores)]++
		}
	}
	return p
}

func (p *QueueProjection) compare(s *Schedule, now time.Time, host HostSample, e RequestEstimate, cores int) string {
	if cores > p.CoreShare {
		return resourceadmission.ReasonExceedsQueueShare
	}
	limits, err := estimateLimits(e)
	if err != nil {
		return "unknown"
	}
	heavy := e.Class == "heavy"
	if drainExceedsWindow(s, now, heavy, limits) {
		return ReasonExceedsWindow
	}
	current, err := drainPick(s, now, heavy, limits, host)
	if err != nil {
		return "unknown"
	}
	if !current.Start && QueueReasonGroup(current.Reason) != "load" && !limits.shortLight {
		return QueueReasonGroup(current.Reason)
	}
	if p.Pressure != "clear" || host.SwapUsed >= s.Load.MaxSwapUsedBytes {
		return "inconclusive"
	}
	// Keep the configured policy immutable. Re-run the same window and time
	// checks, including those evaluated only after the CPU gate opens.
	shadow := *s
	shadow.Load.MaxLoad5PerCPU = float64(p.CoreShare-cores) / float64(host.CPUs)
	shadow.Load.MaxLightLoad5PerCPU = nil
	limits.shortLight = false // The comparison always measures spare CPU capacity.
	candidate, err := drainPick(&shadow, now, heavy, limits, host)
	if err != nil {
		return "unknown"
	}
	switch {
	case current.Start && candidate.Start:
		return "both"
	case current.Start:
		return "current_only"
	case candidate.Start:
		return "share_only"
	default:
		return QueueReasonGroup(candidate.Reason)
	}
}

// capacity separates the queue lease ceiling from the host load estimate.
// Neither count certifies spare CPU time or reserves a lease.
func (p *QueueProjection) capacity(s *Schedule, now time.Time, host HostSample, e RequestEstimate, cores int) string {
	if cores > p.CoreShare {
		return resourceadmission.ReasonExceedsQueueShare
	}
	limits, err := estimateLimits(e)
	if err != nil || limits.Timeout <= 0 || limits.WaitTimeout <= 0 {
		return "unknown"
	}
	heavy := e.Class == "heavy"
	if drainExceedsWindow(s, now, heavy, limits) {
		return ReasonExceedsWindow
	}
	if p.ReservedCores == nil || *p.ReservedCores < 0 || *p.ReservedCores > p.CoreShare || p.Pressure != "clear" || host.SwapUsed >= s.Load.MaxSwapUsedBytes {
		return "inconclusive"
	}
	if cores > p.CoreShare-*p.ReservedCores {
		return "queue_busy"
	}
	shadow := *s
	shadow.Load.MaxLoad5PerCPU = float64(host.CPUs-cores) / float64(host.CPUs)
	shadow.Load.MaxLightLoad5PerCPU = nil
	limits.shortLight = false
	candidate, err := drainPick(&shadow, now, heavy, limits, host)
	if err != nil {
		return "unknown"
	}
	if !candidate.Start {
		return QueueReasonGroup(candidate.Reason)
	}
	return "fits_estimate"
}

// QueueReservations counts only running queue leases. Unknown ownership
// or quarantine makes the entire estimate unavailable.
func QueueReservations(entries []resourceadmission.StatusEntry) *int {
	reserved := 0
	for _, e := range entries {
		if e.State == "waiting" {
			continue
		}
		if e.State != "running" || e.Liveness != "held" {
			return nil
		}
		if e.Pool == "" {
			continue
		}
		if e.Pool != resourceadmission.QueuePool || e.Cores <= 0 || e.Cores > resourceadmission.QueueCoreShare()-reserved {
			return nil
		}
		reserved += e.Cores
	}
	return &reserved
}

// PendingHistory distinguishes explicit preclaim deferrals from execution
// attempts. Retention reasons are not permission to cancel a request.
type PendingHistory struct {
	CPUHold          int            `json:"cpu_hold_requests"`
	CPUHoldPairCheck int            `json:"cpu_hold_pair_checks"`
	BeforeClaim      int            `json:"focus_hold_requests"`
	Repeated         int            `json:"repeated_focus_hold_requests"`
	Retention        map[string]int `json:"replacement_checks"`
}

func (h *PendingHistory) Observe(r *QueueRequestRecord) {
	if r.State != RequestPending {
		return
	}
	if h.Retention == nil {
		h.Retention = map[string]int{}
	}
	reason := r.ReplacementRetentionReason()
	h.Retention[reason]++
	if r.Attempts != 0 || !r.FirstClaimedAt.IsZero() || r.LeaseClaim != "" {
		return
	}
	if r.RetryQueuedAt.IsZero() {
		for _, a := range r.DrainAttempts {
			if a.PreclaimHold == holdCPULoad && a.Worker == nil && a.Mode == "" {
				h.CPUHold++
				if reason == "requires_pair_verification" {
					h.CPUHoldPairCheck++
				}
				break
			}
		}
	}
	seen := false
	for _, a := range r.DrainAttempts {
		if !a.beforeFocusClaim() {
			continue
		}
		if !seen {
			h.BeforeClaim++
		}
		if seen || a.Count > 1 {
			h.Repeated++
			break
		}
		seen = true
	}
}
