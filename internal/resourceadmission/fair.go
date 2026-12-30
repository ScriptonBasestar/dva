package resourceadmission

import (
	"path/filepath"
	"time"
)

const interactiveBurst = 2

func (e entry) directLight() bool {
	return e.Class == "light" && e.Priority == "interactive" && e.Pool == ""
}

func (e entry) queuedLight() bool {
	return e.Class == "light" && e.Priority == "background" && e.Pool == QueuePool && !e.QueueSince.IsZero()
}

// Serialized by state.lock. Only successful starts count. A missing or
// damaged hint cannot reserve capacity or prevent lease cleanup.
func lightTurns(dir string) int {
	var n int
	if readPrivateData(filepath.Join(dir, "light-turns"), &n) != nil {
		return 0
	}
	return min(interactiveBurst, max(0, n))
}

func recordTurn(dir string, e entry) {
	n := 0
	switch {
	case e.directLight():
		n = lightTurns(dir)
		if n == interactiveBurst {
			return
		}
		n++
	case e.queuedLight():
	default:
		return
	}
	if err := writeData(dir, "light-turns", n); err != nil {
		observationWarning("light turns")
	}
}

// Move only ready queued lights ahead of fresh interactive lights. Never
// move an ineligible waiter or cross an aged reservation. The ordinary
// admission loop still checks every capacity and live sponsor constraint.
func lightOrder(waiting []entry, now time.Time, age time.Duration, turns int, idle bool, fits func(entry) bool) {
	if turns < interactiveBurst {
		return
	}
	first := -1
	for i, e := range waiting {
		if !fits(e) {
			continue
		}
		if e.IdleOnly && !idle {
			if now.Sub(e.QueuedAt) >= age {
				first = -1
			}
			continue
		}
		if !e.queuedLight() && now.Sub(e.QueuedAt) >= age {
			first = -1
			continue
		}
		if e.directLight() && first < 0 {
			first = i
		}
		if e.queuedLight() && first >= 0 {
			copy(waiting[first+1:i+1], waiting[first:i])
			waiting[first] = e
			first++
		}
	}
}
