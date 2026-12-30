//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func TestLightRunsBeforeLoadBlockedHeavy(t *testing.T) {
	for _, tc := range []struct {
		at    string
		load  float64
		first string
	}{
		{"17:00", 2, "light"},
		{"17:00", 3, "heavy"}, // Both lanes held.
		{"10:00", 1, "light"}, // At the focus heavy limit.
		{"10:00", 0, "heavy"},
	} {
		t.Run(tc.at+tc.first, func(t *testing.T) {
			checkLoadOrder(t, tc.at, tc.load, tc.first)
		})
	}
}

func checkLoadOrder(t *testing.T, at string, load float64, first string) {
	now := kst(t, at)
	config := strings.Replace(adrSchedule, `"max_load5_per_cpu": 0.25`, `"max_load5_per_cpu": 0.25, "max_light_load5_per_cpu": 0.6`, 1)
	config = strings.Replace(config, `"version": 1`, `"version": 1, "focus_heavy_workers": 1`, 1)
	d := drainer{sched: mustSchedule(t, config).ForAsyncDrain()}
	rows := []QueueRequestRecord{
		{ID: "heavy", State: RequestPending, RequestedAt: now.Add(-time.Hour), Estimate: RequestEstimate{Class: "heavy", WaitTimeout: "1m", Timeout: "1m"}},
		{ID: "light", State: RequestPending, RequestedAt: now.Add(-time.Minute), Estimate: RequestEstimate{Class: "light", WaitTimeout: "1m", Timeout: "1m"}},
	}
	host := HostSample{CPUs: 4, Load5: load}
	got := d.pendingTurn(t.Context(), rows, now.Add(-24*time.Hour), now, host)
	if len(got) != 2 || got[0].ID != first || got[0].ID == got[1].ID {
		t.Fatalf("unexpected ordering: %+v", got)
	}
}

func TestShortTurnUsesHeldHeavyLaneOnce(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "policy.json")
	writeIntakeFile(t, file, drainTestPolicyJSON)
	policy, digest, err := resourceadmission.ReadPolicy(file)
	if err != nil {
		t.Fatal(err)
	}
	d := drainer{policy: policy, digest: digest, sched: mustSchedule(t, adrSchedule), paths: drainPaths{Claims: filepath.Join(dir, "claims")}}
	now := kst(t, "03:00")
	request := func(id, class, limit string) QueueRequestRecord {
		return QueueRequestRecord{ID: id, State: RequestPending, RequestedAt: now.Add(-time.Hour), Estimate: RequestEstimate{Class: class, WaitTimeout: "1m", Timeout: limit}}
	}
	order := func() string {
		rows := []QueueRequestRecord{request("a", "heavy", "5m"), request("b", "light", "1m"), request("c", "light", "20s")}
		return d.pendingTurn(t.Context(), rows, now.Add(-24*time.Hour), now, idleHost)[0].ID
	}
	if got := order(); got != "a" {
		t.Fatal(got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lease, err := resourceadmission.Acquire(ctx, d.paths.Claims, policy, digest, "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lease.Complete(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	d.opts.FitBeforeYield = true
	d.opts.YieldAt = now.Add(6*time.Minute + 30*time.Second)
	if got := order(); got != "a" {
		t.Fatal("head lost its yield reservation", got)
	}
	d.opts = DrainOptions{}
	if got := order(); got != "c" {
		t.Fatal("short request was not selected", got)
	}
	if d.backfill.fits(now, "heavy", time.Second) || d.backfill.fits(now.Add(50*time.Second), "light", 20*time.Second) {
		t.Fatal("pinned estimate exceeded turn")
	}
	d.backfill.id = ""
	if got := order(); got != "a" {
		t.Fatal("second bypass", got)
	}
}

func TestBackfillRefusesUncertainOrReservedCapacity(t *testing.T) {
	p := resourceadmission.Policy{Capacity: 4, MaxRunning: 3, MaxHeavy: 1, Weights: map[string]int{"heavy": 2, "light": 1}}
	h := resourceadmission.StatusEntry{Class: "heavy", State: "running", Liveness: "held"}
	for _, extra := range []resourceadmission.StatusEntry{
		{State: "waiting"}, {State: "running", Liveness: "unknown", Class: "light"}, {State: "running", Liveness: "held", Class: "light", Pool: "queue", Cores: 1},
	} {
		if busyHeavyLane(p, []resourceadmission.StatusEntry{h, extra}) {
			t.Fatal(extra)
		}
	}
	p.Capacity = 2
	if busyHeavyLane(p, []resourceadmission.StatusEntry{h}) {
		t.Fatal("no spare point")
	}
}

func TestOpenHeavyTurnRestoresRepositoryOrder(t *testing.T) {
	now := kst(t, "03:00")
	d := drainer{sched: mustSchedule(t, adrSchedule), paths: drainPaths{Claims: filepath.Join(t.TempDir(), "claims")}}
	job := func(id, limit string, age time.Duration) QueueRequestRecord {
		return QueueRequestRecord{ID: id, CommonDir: id, State: RequestPending, RequestedAt: now.Add(-age),
			Estimate: RequestEstimate{Class: "heavy", WaitTimeout: "5m", Timeout: limit}}
	}
	last := job("previous", "50m", 3*time.Hour)
	last.State, last.Attempts, last.FirstClaimedAt, last.FinishedAt = RequestFail, 1, now.Add(-25*time.Minute), now.Add(-time.Minute)
	head := job("long", "30m", 2*time.Hour)
	short := job("short", "10m", time.Hour)
	first := func(at time.Time, rows ...QueueRequestRecord) string {
		t.Helper()
		d.doc.ShortTurns = nil
		return d.pendingTurn(t.Context(), rows, at.Add(-24*time.Hour), at, idleHost)[0].ID
	}
	if got := first(now, head, short, last); got != "short" || !d.backfill.fits(now, "heavy", 11*time.Minute) || d.backfill.fits(now, "heavy", 16*time.Minute) || d.backfill.fits(now, "light", time.Minute) {
		t.Fatalf("invalid bounded turn %s %+v", got, d.backfill)
	}
	checkTurn := func(reason, selected string) {
		t.Helper()
		got := d.doc.ShortTurns
		if len(got) != 1 || got[0].Reason != reason || got[0].Selected != selected || got[0].Head != head.ID || !got[0].At.Equal(now) {
			t.Fatalf("unexpected short turn: %+v", got)
		}
	}
	checkTurn("selected_heavy", short.ID)
	overdue := head
	overdue.FirstQueuedAt = now.Add(-24 * time.Hour)
	if got := first(now, overdue, short, last); got != "long" {
		t.Fatalf("overdue heavy turn lost to %s", got)
	}
	next := job("next", "2m", 50*time.Minute)
	short.State, short.Attempts, short.FirstClaimedAt, short.FinishedAt = RequestPass, 1, now, now.Add(time.Minute)
	if got := first(now.Add(time.Minute), last, head, short, next); got != "long" {
		t.Fatalf("second short bypassed waiting head: %s", got)
	}
	if got := first(now, head, next); got != "long" {
		t.Fatal("promoted without history")
	}
	d.opts.YieldAt = now.Add(time.Hour)
	if got := first(now, last, head, next); got != "long" {
		t.Fatal("ignored reserved yield")
	}
	d.opts = DrainOptions{}
	head.QueuePriority = "urgent"
	if got := first(now, last, head, next); got != "long" {
		t.Fatal("bypassed urgent head")
	}
	checkTurn("urgent_head", "")
	head.QueuePriority = ""
	next.CommonDir = head.CommonDir
	if got := first(now, last, head, next); got != "long" {
		t.Fatal("reordered one repository")
	}
	next.CommonDir = next.ID
	if got := first(kst(t, "07:50"), last, head, next); got != "long" {
		t.Fatal("crossed open window")
	}
	retry := job("retry", "30m", time.Hour)
	retry.Attempts, retry.RetryQueuedAt = 1, now
	if got := first(now, head, next, last, retry); got != "long" {
		t.Fatal("reused an opportunity after retry")
	}
	next.DrainEstimate = &RequestEstimate{Class: "heavy", WaitTimeout: "5m", Timeout: "30m"}
	if got := first(now, last, head, next); got != "long" {
		t.Fatal("ignored pinned limit")
	}
	checkTurn("no_eligible_short", "")
}
