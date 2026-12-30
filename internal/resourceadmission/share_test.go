package resourceadmission

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// withCPUs fixes the host size QueueCoreShare reads.
func withCPUs(t *testing.T, n int) {
	t.Helper()
	old := numCPU
	numCPU = func() int { return n }
	t.Cleanup(func() { numCPU = old })
}

func sharePolicy() Policy {
	return Policy{Capacity: 4, MaxRunning: 3, MaxHeavy: 1, Weights: map[string]int{"heavy": 2, "light": 1}, AgingInterval: "1m"}
}

func shareDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// waitForWaiting polls until a waiting entry matching match is recorded.
func waitForWaiting(ctx context.Context, t *testing.T, dir, digest string, match func(StatusEntry) bool) {
	t.Helper()
	for {
		entries, err := Status(ctx, dir, digest)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.State == "waiting" && match(e) {
				return
			}
		}
		select {
		case <-ctx.Done():
			t.Fatal("waiting request not registered")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestQueueCoreShare(t *testing.T) {
	for _, tc := range []struct{ cpus, want int }{{1, 1}, {2, 1}, {3, 1}, {20, 10}, {21, 10}} {
		withCPUs(t, tc.cpus)
		if got := QueueCoreShare(); got != tc.want {
			t.Errorf("QueueCoreShare with %d CPUs = %d, want %d", tc.cpus, got, tc.want)
		}
	}
}

func TestQueuePointShareRoundsDown(t *testing.T) {
	for _, tc := range []struct{ capacity, want int }{{4, 2}, {5, 2}, {1, 0}} {
		if got := QueuePointShare(Policy{Capacity: tc.capacity}); got != tc.want {
			t.Errorf("QueuePointShare(capacity %d) = %d, want %d", tc.capacity, got, tc.want)
		}
	}
}

func TestQueueCoresDefaults(t *testing.T) {
	withCPUs(t, 20)
	for _, tc := range []struct {
		class    string
		declared int
		want     int
	}{{"light", 0, 1}, {"heavy", 0, 10}, {"light", 3, 3}, {"heavy", 4, 4}} {
		if got := QueueCores(tc.class, tc.declared); got != tc.want {
			t.Errorf("QueueCores(%s, %d) = %d, want %d", tc.class, tc.declared, got, tc.want)
		}
	}
}

func TestCheckQueueShare(t *testing.T) {
	withCPUs(t, 8) // core share 4
	p := sharePolicy()
	if err := CheckQueueShare(p, "heavy", 4); err != nil {
		t.Fatalf("heavy within both shares: %v", err)
	}
	var shareErr *QueueShareError
	if err := CheckQueueShare(p, "light", 5); !errors.As(err, &shareErr) || shareErr.Limit != QueueLimitCores || shareErr.Want != 5 || shareErr.Share != 4 {
		t.Fatalf("cores over the share: %v", err)
	}
	odd := p
	odd.Capacity = 3 // point share 1: a heavy (2 points) never fits
	if err := CheckQueueShare(odd, "heavy", 1); !errors.As(err, &shareErr) || shareErr.Limit != QueueLimitPoints || shareErr.Want != 2 || shareErr.Share != 1 {
		t.Fatalf("points over the share: %v", err)
	}
	if err := CheckQueueShare(odd, "heavy", 9); !errors.As(err, &shareErr) || shareErr.Limit != QueueLimitCores {
		t.Fatalf("cores are checked before points: %v", err)
	}
	if err := CheckQueueShare(p, "light", 0); err == nil || errors.As(err, &shareErr) {
		t.Fatalf("zero cores: %v", err)
	}
	if err := CheckQueueShare(p, "medium", 1); err == nil || errors.As(err, &shareErr) {
		t.Fatalf("unknown class: %v", err)
	}
}

func TestQueueWorkerLimit(t *testing.T) {
	p := sharePolicy()
	if got := QueueWorkerLimit(p, "heavy", 3); got != 3 {
		t.Errorf("no worker limit: %d, want the cores 3", got)
	}
	p.WorkerLimits = map[string]int{"heavy": 2, "light": 8}
	if got := QueueWorkerLimit(p, "heavy", 3); got != 2 {
		t.Errorf("smaller worker limit: %d, want 2", got)
	}
	if got := QueueWorkerLimit(p, "light", 1); got != 1 {
		t.Errorf("smaller cores: %d, want 1", got)
	}
}

func TestLightWarningCoexistence(t *testing.T) {
	withCPUs(t, 8)
	direct := Share{RequireIdle: true, InteractiveWarning: true}
	for _, tc := range []struct {
		name, class, priority               string
		cores, maxRunning                   int
		ordinary, limited, tight            bool
		second, quarantine, launching, want bool
	}{
		{name: "limited interactive", class: "light", priority: "interactive", limited: true, want: true},
		{name: "ordinary interactive", class: "light", priority: "interactive", ordinary: true},
		{name: "limited launching", class: "light", priority: "interactive", limited: true, launching: true},
		{name: "limited quarantined", class: "light", priority: "interactive", limited: true, quarantine: true},
		{name: "limited capacity", class: "light", priority: "interactive", limited: true, tight: true},
		{name: "limited max running", class: "light", priority: "interactive", limited: true, maxRunning: 1},
		{name: "one background worker", class: "light", priority: "background", cores: 1, want: true},
		{name: "global limit", class: "light", priority: "background", cores: 1, maxRunning: 1},
		{name: "two workers", class: "light", priority: "background", cores: 1, second: true},
		{name: "two cores", class: "light", priority: "background", cores: 2},
		{name: "heavy", class: "heavy", priority: "background", cores: 1},
		{name: "interactive queue", class: "light", priority: "interactive", cores: 1},
		{name: "unsettled launch", class: "light", priority: "background", cores: 1, launching: true},
		{name: "quarantine", class: "light", priority: "background", cores: 1, quarantine: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, p := shareDir(t), sharePolicy()
			if tc.tight {
				p.Weights["light"] = 3
			}
			if tc.maxRunning != 0 {
				p.MaxRunning = tc.maxRunning
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			acquire := func() *Lease {
				t.Helper()
				share := Share{Pool: QueuePool, Cores: tc.cores}
				if tc.limited {
					share = direct
				} else if tc.ordinary {
					share = Share{}
				}
				lease, err := AcquireShare(ctx, dir, p, "same", tc.class, tc.priority, share)
				if err != nil {
					t.Fatal(err)
				}
				return lease
			}
			worker := acquire()
			if tc.quarantine {
				if err := worker.Quarantine(); err != nil {
					t.Fatal(err)
				}
			} else {
				defer func() {
					if err := worker.Complete(ctx); err != nil {
						t.Error(err)
					}
				}()
			}
			if tc.second {
				second := acquire()
				defer func() {
					if err := second.Complete(ctx); err != nil {
						t.Error(err)
					}
				}()
			}
			if tc.launching {
				if err := worker.BeginLaunch(ctx); err != nil {
					t.Fatal(err)
				}
			}
			wait, stop := context.WithTimeout(ctx, 150*time.Millisecond)
			defer stop()
			lease, err := AcquireShare(wait, dir, p, "same", "light", "interactive", direct)
			if lease != nil {
				if closeErr := lease.Complete(ctx); closeErr != nil {
					t.Fatal(closeErr)
				}
			}
			var blocked *QuarantineBlockedError
			// BSD ports without a stable boot identity must refuse even a
			// held, otherwise eligible queue worker.
			want := tc.want && stableBoot(bootID())
			switch {
			case want && err == nil && lease != nil:
			case tc.quarantine && errors.As(err, &blocked):
			case !want && !tc.quarantine && errors.Is(err, context.DeadlineExceeded):
			default:
				t.Fatalf("unexpected coexistence: lease=%v err=%v", lease, err)
			}
		})
	}
}

func TestAcquireShareRefusesBeforeWriting(t *testing.T) {
	withCPUs(t, 4) // core share 2
	dir := shareDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var shareErr *QueueShareError
	if _, err := AcquireShare(ctx, dir, sharePolicy(), "same", "light", "normal", Share{Pool: QueuePool, Cores: 3}); !errors.As(err, &shareErr) {
		t.Fatalf("oversized queue lease: %v", err)
	}
	for _, s := range []Share{{Cores: 1}, {Pool: "other", Cores: 1}, {Pool: QueuePool}} {
		if _, err := AcquireShare(ctx, dir, sharePolicy(), "same", "light", "normal", s); err == nil {
			t.Fatalf("share %+v accepted", s)
		}
	}
	entries, err := readEntries(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("a refused share wrote state: %+v %v", entries, err)
	}
}

// The core share holds back a second queue lease while an ordinary lease is
// still admitted, and status shows pool and cores.
func TestQueueCoreShareHoldsQueueNotPeople(t *testing.T) {
	withCPUs(t, 2) // core share 1
	dir := shareDir(t)
	p := sharePolicy()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	first, err := AcquireShare(ctx, dir, p, "same", "light", "normal", Share{Pool: QueuePool, Cores: 1})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := Status(ctx, dir, "same")
	if err != nil || len(entries) != 1 || entries[0].Pool != QueuePool || entries[0].Cores != 1 {
		t.Fatalf("status: %+v %v", entries, err)
	}
	wait, stop := context.WithTimeout(ctx, 150*time.Millisecond)
	defer stop()
	if _, err := AcquireShare(wait, dir, p, "same", "light", "normal", Share{Pool: QueuePool, Cores: 1}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second queue lease over the core share: %v", err)
	}
	person, err := Acquire(ctx, dir, p, "same", "light", "normal")
	if err != nil {
		t.Fatalf("an ordinary lease is held to no share: %v", err)
	}
	for _, l := range []*Lease{person, first} {
		if err := l.Complete(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// The point share holds a queue light behind a running queue heavy even with
// cores to spare, and the held queue claim does not block the next request.
func TestQueuePointShareAndNoHeadOfLineBlocking(t *testing.T) {
	withCPUs(t, 8) // core share 4, point share 2
	dir := shareDir(t)
	p := sharePolicy()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	heavy, err := AcquireShare(ctx, dir, p, "same", "heavy", "normal", Share{Pool: QueuePool, Cores: 1})
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := AcquireShare(waitCtx, dir, p, "same", "light", "normal", Share{Pool: QueuePool, Cores: 1})
		done <- err
	}()
	waitForWaiting(ctx, t, dir, "same", func(e StatusEntry) bool { return e.Pool == QueuePool })
	person, err := Acquire(ctx, dir, p, "same", "light", "normal")
	if err != nil {
		t.Fatalf("a share-held queue claim blocked the next request: %v", err)
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("queue light over the point share was admitted: %v", err)
	}
	for _, l := range []*Lease{person, heavy} {
		if err := l.Complete(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// An aged queue heavy that only the share holds back reserves no global
// capacity: the light behind it still starts.
func TestShareHeldAgedHeavyReservesNothing(t *testing.T) {
	withCPUs(t, 8) // core share 4, point share 2
	dir := shareDir(t)
	p := sharePolicy()
	p.MaxRunning = 4
	p.AgingInterval = "10ms"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var held []*Lease
	queued, err := AcquireShare(ctx, dir, p, "same", "light", "normal", Share{Pool: QueuePool, Cores: 1})
	if err != nil {
		t.Fatal(err)
	}
	held = append(held, queued)
	for range 2 {
		l, err := Acquire(ctx, dir, p, "same", "light", "normal")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, l)
	}
	// 3 of 4 points used: the queue heavy is held by the point share
	// (1 + 2 > 2) and by global capacity (3 + 2 > 4).
	waitCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := AcquireShare(waitCtx, dir, p, "same", "heavy", "normal", Share{Pool: QueuePool, Cores: 2})
		done <- err
	}()
	waitForWaiting(ctx, t, dir, "same", func(e StatusEntry) bool { return e.Class == "heavy" })
	time.Sleep(30 * time.Millisecond) // past aging_interval
	light, err := Acquire(ctx, dir, p, "same", "light", "normal")
	if err != nil {
		t.Fatalf("a share-held aged heavy reserved capacity: %v", err)
	}
	held = append(held, light)
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("queue heavy: %v", err)
	}
	for _, l := range held {
		if err := l.Complete(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBoundQueueCompanion(t *testing.T) {
	withCPUs(t, 20)
	p, dir := sharePolicy(), shareDir(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	claim := func(class string, cores int, parent string) *Lease {
		l, err := AcquireShare(ctx, dir, p, "same", class, "background", Share{Pool: QueuePool, Cores: cores, CompanionOf: parent})
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	heavy := claim("heavy", 8, "")
	defer func() {
		if err := heavy.Complete(ctx); err != nil {
			t.Error(err)
		}
	}()
	blocked := func(parent string, cores int) {
		wait, stop := context.WithTimeout(ctx, 100*time.Millisecond)
		defer stop()
		l, err := AcquireShare(wait, dir, p, "same", "light", "background", Share{Pool: QueuePool, Cores: cores, CompanionOf: parent})
		if l != nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected held light: %v %v", l, err)
		}
	}
	blocked("", 1)
	blocked("other", 1)
	light := claim("light", 1, heavy.ID())
	blocked(heavy.ID(), 1)
	if err := light.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	next := claim("light", 2, heavy.ID())
	if err := next.Complete(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestQueuePairLimits(t *testing.T) {
	p := sharePolicy()
	h := entry{ID: "h", Class: "heavy", Pool: QueuePool, Priority: "background", Cores: 8, leaseHeld: true, SupervisorPID: 1}
	r := entry{Class: "light", Priority: "background", Pool: QueuePool, Cores: 2, CompanionOf: "h", SupervisorPID: 1}
	var q queueUsage
	q.add(h, 2)
	if !q.fits(p, r, 10, 2) || q.fits(p, r, 9, 2) {
		t.Fatal("core limit")
	}
	for _, change := range []func(*entry){
		func(e *entry) { e.SupervisorPID = 2 }, func(e *entry) { e.leaseHeld = false }, func(e *entry) { e.Launching = 1 }, func(e *entry) { e.Priority = "normal" }, func(e *entry) { e.Class = "light" },
	} {
		bad := h
		change(&bad)
		var used queueUsage
		used.add(bad, 2)
		if used.fits(p, r, 10, 2) {
			t.Fatal("invalid sponsor", bad)
		}
	}
	r.IdleOnly = true
	if q.fits(p, r, 10, 2) {
		t.Fatal("idle-only light cannot share")
	}
}

func TestPairWaitReasonPreservesGlobalCapacity(t *testing.T) {
	p := sharePolicy()
	h := entry{ID: "h", State: "running", Class: "heavy", Pool: QueuePool, Priority: "background", Cores: 8, leaseHeld: true, SupervisorPID: 1}
	l := entry{Class: "light", Priority: "background", Pool: QueuePool, Cores: 1, CompanionOf: "h", SupervisorPID: 1}
	person := entry{State: "running", Class: "light", leaseHeld: true}
	active := []entry{h, person, person}
	if reason := admissionWaitReason(active, p, p.MaxRunning, l, 10, 2); reason != "resource capacity" {
		t.Fatal(reason)
	}
	l.CompanionOf = ""
	if reason := admissionWaitReason(active, p, p.MaxRunning, l, 10, 2); reason != "queue resource share" {
		t.Fatal(reason)
	}
}
