//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func TestShadowEligibility(t *testing.T) {
	at := kst(t, "17:00")
	s := mustSchedule(t, adrSchedule)
	h := HostSample{CPUs: 4, Load5: 12}
	p := resourceadmission.Policy{Weights: map[string]int{"heavy": 2, "light": 1}, Capacity: 4, MaxHeavy: 1, MaxRunning: 3}
	good := QueueRequestRecord{State: RequestPending, CommonDir: "one", Key: "one", RequestedAt: at.Add(-time.Hour), Estimate: RequestEstimate{Class: "light", Timeout: "30s", WaitTimeout: "1m"}}
	slow, delayed, remote := good, good, good
	slow.Estimate.Timeout = "5m"
	delayed.QueueDebounce = 2 * time.Hour
	remote.Executor = "remote"
	rows := []QueueRequestRecord{good, slow, delayed, remote}
	if n := shadowEligible(at, h, s, rows, nil, p, nil); n == nil || *n != 1 || HostGate(s, at, h).Start {
		t.Fatal(n)
	}
	busy := []resourceadmission.StatusEntry{{State: "running", Class: "light", Liveness: "held"}}
	if n := shadowEligible(at, h, s, rows, busy, p, nil); n == nil || *n != 1 {
		t.Fatal(n)
	}
	busy = append(busy, busy[0], busy[0])
	if n := shadowEligible(at, h, s, rows, busy, p, nil); n == nil || *n != 0 {
		t.Fatal(n)
	}
	busy[0].Liveness = "unknown"
	if shadowEligible(at, h, s, rows, busy, p, nil) != nil {
		t.Fatal("unknown became a count")
	}
}

func TestCompanionEffectiveWorkerCap(t *testing.T) {
	if resourceadmission.QueueCoreShare() < 3 {
		t.Skip("host lacks three queue cores")
	}
	at := kst(t, "17:00")
	s := mustSchedule(t, adrSchedule)
	h := HostSample{CPUs: 8, Load5: 12}
	p := resourceadmission.Policy{Weights: map[string]int{"heavy": 2, "light": 1}, Capacity: 4, MaxHeavy: 1, MaxRunning: 3}
	r := QueueRequestRecord{State: RequestPending, CommonDir: "one", Key: "one", RequestedAt: at.Add(-time.Hour), Estimate: RequestEstimate{Class: "light", Timeout: "30s", WaitTimeout: "1m", Cores: 2}}
	claims := []resourceadmission.StatusEntry{{Pool: resourceadmission.QueuePool, Class: "heavy", Priority: "background", ID: "sponsor", Cores: 1, Liveness: "held", State: "running"}}
	parent := &shadowParent{id: "sponsor", key: "two", common: "two", spare: 2}
	if n := shadowEligible(at, h, s, []QueueRequestRecord{r}, claims, p, parent); n == nil || *n != 1 {
		t.Fatal(n)
	}
	if n := shadowEligible(at, h, s, []QueueRequestRecord{r}, nil, p, nil); n == nil || *n != 0 {
		t.Fatal(n)
	}
}

func TestCancelledShadowIsUnknown(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if rows, ok := shadowRows(ctx, RequestStore{Dir: t.TempDir()}); ok || rows != nil {
		t.Fatal(rows)
	}
}
