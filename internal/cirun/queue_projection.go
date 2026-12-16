package cirun

import (
	"math"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// QueueProjection compares two schedule filters, never admission decisions.
// A request is counted independently, without subtracting other candidates.
type QueueProjection struct {
	Load5     float64                     `json:"load5"`
	CPUs      int                         `json:"cpus"`
	SwapUsed  int64                       `json:"swap_used_bytes"`
	CoreShare int                         `json:"queue_core_share"`
	MaxLoad   float64                     `json:"max_load5_per_cpu"`
	Pressure  string                      `json:"pressure"`
	Classes   map[string]*ClassProjection `json:"classes"`
}

type ClassProjection struct {
	Outcomes          map[string]int `json:"outcomes"`
	OldestWaitSeconds *int64         `json:"oldest_wait_seconds"`
	UnknownWait       int            `json:"unknown_wait"`
	NoRecordedAttempt int            `json:"no_recorded_attempt"`
}

// ProjectQueue reuses the host gate's sample. Outside load windows there is
// no CPU policy to compare. Invalid probes cannot produce positive evidence.
func ProjectQueue(s *Schedule, now time.Time, host HostSample, records []QueueRequestRecord) *QueueProjection {
	if s.ModeAt(now) != modeLoad || host.Err != nil || host.CPUs < 1 || host.SwapUsed < 0 || host.Load5 < 0 || math.IsNaN(host.Load5) || math.IsInf(host.Load5, 0) {
		return nil
	}
	p := &QueueProjection{Load5: host.Load5, CPUs: host.CPUs, SwapUsed: host.SwapUsed, CoreShare: resourceadmission.QueueCoreShare(), MaxLoad: s.Load.MaxLoad5PerCPU, Pressure: "unavailable", Classes: map[string]*ClassProjection{}}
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
			c = &ClassProjection{Outcomes: map[string]int{}}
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
		switch {
		case rec.timeoutRetryAt(now).After(now):
			c.Outcomes[reasonTimeoutBackoff]++
		case class == "unknown" || e.Cores < 0:
			c.Outcomes["unknown"]++
		default:
			c.Outcomes[p.compare(s, now, host, e, resourceadmission.QueueCores(class, e.Cores))]++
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
	if !current.Start && QueueReasonGroup(current.Reason) != "load" {
		return QueueReasonGroup(current.Reason)
	}
	if p.Pressure != "clear" || host.SwapUsed >= s.Load.MaxSwapUsedBytes {
		return "inconclusive"
	}
	// Keep the configured policy immutable. Re-run the same window and time
	// checks, including those evaluated only after the CPU gate opens.
	shadow := *s
	shadow.Load.MaxLoad5PerCPU = float64(p.CoreShare-cores) / float64(host.CPUs)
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
