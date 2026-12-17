//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"strings"
	"testing"
	"time"
)

func TestFocusHeavyWorkerPolicy(t *testing.T) {
	s := mustSchedule(t, strings.Replace(adrSchedule, `"version": 1`, `"version": 1, "focus_heavy_workers": 2`, 1))
	now := kst(t, "10:00")
	if s.Gate(now, true, time.Minute, idleHost).Start {
		t.Fatal("synchronous gate must remain unchanged")
	}
	async := s.ForAsyncDrain()
	if !async.Gate(now, true, time.Minute, idleHost).Start {
		t.Fatal("asynchronous focus must allow heavy")
	}
	if pick, err := drainPick(async, now, true, heavyLimits(time.Minute), idleHost); err != nil || !pick.Start {
		t.Fatalf("focus admission: %+v %v", pick, err)
	}
	busy := idleHost
	busy.Load5 = float64(busy.CPUs)
	if async.Gate(now, true, time.Minute, busy).Start {
		t.Fatal("focus must enforce load")
	}
	if pick, err := drainPick(async, kst(t, "08:59"), true, heavyLimits(5*time.Minute), idleHost); err != nil || pick.Start {
		t.Fatalf("existing focus boundary must remain: %+v %v", pick, err)
	}
}
