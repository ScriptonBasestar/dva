//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func TestShadowNeverGrantsAdmission(t *testing.T) {
	s := mustSchedule(t, adrSchedule)
	start := kst(t, "17:00")
	h := HostSample{CPUs: 4, Load5: 3, pressureReason: func() string { return "" }}
	w := shadowWindow{previous: start}
	for i := 1; i <= 6; i++ {
		p := idlePoint{at: start.Add(time.Duration(i) * 5 * time.Second), percent: 40}
		r := w.compare(s, p, h)
		if (r.Shadow == "would_start") != (i == 6) || r.Current != "load" || s.permitsCompanion(p.at, h) {
			t.Fatalf("%d %+v", i, r)
		}
	}
	for _, cause := range []string{"gap", "pressure", "low", "swap", "focus", "missing"} {
		t.Run(cause, func(t *testing.T) {
			test := w
			host := h
			p := idlePoint{at: start.Add(35 * time.Second), percent: 55}
			switch cause {
			case "gap":
				p.at = p.at.Add(2 * time.Second)
			case "low":
				p.percent = 39
			case "pressure":
				host.pressureReason = func() string { return "pressure" }
			case "swap":
				host.SwapUsed = s.Load.MaxSwapUsedBytes
			case "focus":
				p.at = kst(t, "10:00")
			case "missing":
				host.CPUs = 0
			}
			if r := test.compare(s, p, host); r.Shadow == "would_start" || test.intervals != 0 {
				t.Fatal(r)
			}
		})
	}
}

func TestObserveChoiceIsPassive(t *testing.T) {
	now := time.Now()
	d := drainer{observer: &drainObserver{events: make(chan resourceadmission.DrainEvent, 1)}, companionOf: "parent"}
	parent := QueueRequestRecord{CommonDir: "same", ID: "heavy", Key: "heavy"}
	r := QueueRequestRecord{CommonDir: "same", Key: "key", ID: "light", State: RequestPending, RequestedAt: now, Estimate: RequestEstimate{Class: "light", Timeout: "30s"}}
	if d.chooseLight([]QueueRequestRecord{r}, parent, now, 1, true) != nil {
		t.Fatal("same repo")
	}
	r.CommonDir = "different"
	if d.chooseLight([]QueueRequestRecord{r}, parent, now, 1, true) == nil {
		t.Fatal("eligible light")
	}
	d.observeLight("selected", parent.ID, r.ID)
	if len(d.observer.events) != 1 || d.observer.dropped.Load() != 1 {
		t.Fatal("queue full")
	}
	if e := <-d.observer.events; e.Reason != "reject_same_repo" || e.Path != "companion" || e.Candidate != "light" {
		t.Fatal(e)
	}
}

func TestObserverDrainsAfterCancellation(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	d := drainer{paths: drainPaths{Claims: dir}, sched: mustSchedule(t, adrSchedule)}
	stop := d.startObserver(ctx)
	d.observeLight("stop_signaled", "parent", "child")
	stop()
	rows, err := resourceadmission.Observations(t.Context(), dir, time.Now())
	if err != nil || len(rows) != 1 || rows[0].Drain.Reasons["stop_signaled"] != 1 {
		t.Fatal(rows, err)
	}
}
