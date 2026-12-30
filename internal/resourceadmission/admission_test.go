package resourceadmission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestSlotDeadlineAlreadyExpiredBeforeWait(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	err := waitForSlot(ctx, "resource capacity")
	if !errors.Is(err, context.DeadlineExceeded) || err.Error() != "resource admission timed out waiting for resource capacity: context deadline exceeded" {
		t.Fatalf("unexpected deadline result: %v", err)
	}
	if SlotWaitExpired(err) || SlotWaitReason(err) != "" {
		t.Fatal("deadline before the wait was reported as a slot timeout")
	}
}

func TestCapacityAndCanceledWait(t *testing.T) {
	// Real state I/O must not consume the deadline intended for slot waiting.
	synctest.Test(t, testCapacityAndCanceledWait)
}

func testCapacityAndCanceledWait(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := Policy{Capacity: 4, MaxRunning: 3, MaxHeavy: 1, Weights: map[string]int{"heavy": 2, "light": 1}, AgingInterval: "1m"}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	heavy, err := Acquire(ctx, dir, p, "fingerprint", "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	one, err := Acquire(ctx, dir, p, "fingerprint", "light", "normal")
	if err != nil {
		t.Fatal(err)
	}
	two, err := Acquire(ctx, dir, p, "fingerprint", "light", "normal")
	if err != nil {
		t.Fatal(err)
	}
	wait, cancelWait := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancelWait()
	if _, err := Acquire(wait, dir, p, "fingerprint", "light", "normal"); !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "resource capacity") || !SlotWaitExpired(err) || SlotWaitReason(err) != "resource capacity" {
		t.Fatalf("expected timeout, got %v", err)
	}
	if err = one.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	if err = two.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	if err = heavy.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	entries, err := readEntries(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("left entries: %+v %v", entries, err)
	}
}

func TestRestrictedWaitReason(t *testing.T) {
	p := Policy{Capacity: 4, MaxRunning: 3, Weights: map[string]int{"light": 1}}
	running := []entry{{State: "running", Class: "light"}}
	for req, want := range map[bool]string{true: "memory warning light task limit", false: "idle host required"} {
		request := entry{Class: "light", InteractiveWarning: req, IdleOnly: !req}
		if got := admissionWaitReason(running, p, 1, request, 4, 4); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestAdmissionWaitReason(t *testing.T) {
	p := Policy{Capacity: 4, MaxRunning: 3, MaxHeavy: 1, Weights: map[string]int{"heavy": 2, "light": 1}}
	for _, tc := range []struct {
		name          string
		entries       []entry
		request       entry
		cores, points int
		want          string
	}{
		{"capacity", []entry{{State: "running", Class: "heavy"}, {State: "running", Class: "heavy"}}, entry{Class: "light"}, 4, 4, "resource capacity"},
		{"running", []entry{{State: "running", Class: "light"}, {State: "running", Class: "light"}, {State: "running", Class: "light"}}, entry{Class: "light"}, 4, 4, "running task limit"},
		{"heavy", []entry{{State: "running", Class: "heavy"}}, entry{Class: "heavy"}, 4, 4, "heavy task limit"},
		{"background queue blocking interactive", []entry{{State: "running", Class: "heavy", Priority: "background", Pool: QueuePool, Cores: 1}, {State: "running", Class: "light"}}, entry{Class: "heavy", Priority: "interactive"}, 4, 4, "heavy task limit (background queue occupies a heavy slot)"},
		{"waiting background does not occupy a slot", []entry{{State: "waiting", Class: "heavy", Priority: "background", Pool: QueuePool, Cores: 1}, {State: "running", Class: "heavy"}}, entry{Class: "heavy", Priority: "interactive"}, 4, 4, "heavy task limit"},
		{"share", []entry{{State: "running", Class: "light", Pool: QueuePool, Cores: 1}}, entry{Class: "light", Pool: QueuePool, Cores: 1}, 1, 4, "queue resource share"},
		{"fairness", nil, entry{Class: "light"}, 4, 4, "another waiting task or reserved capacity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := admissionWaitReason(tc.entries, p, p.MaxRunning, tc.request, tc.cores, tc.points); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBlockedHeavyDoesNotOccupyLightSlots(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := Policy{Capacity: 4, MaxRunning: 3, MaxHeavy: 1, Weights: map[string]int{"heavy": 2, "light": 1}, AgingInterval: "1m"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	heavy, err := Acquire(ctx, dir, p, "same", "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, err := Acquire(waitCtx, dir, p, "same", "heavy", "normal"); done <- err }()
	for {
		status, err := Status(ctx, dir, "same")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range status {
			if e.State == "waiting" {
				found = true
			}
		}
		if found {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("waiting request not registered")
		case <-time.After(10 * time.Millisecond):
		}
	}
	light, err := Acquire(ctx, dir, p, "same", "light", "normal")
	if err != nil {
		t.Fatal(err)
	}
	stop()
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("wait cancellation: %v", err)
	}
	if err = light.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	if err = heavy.Complete(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestAgedHeavyReservesCapacityAgainstRollingLights(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	p := Policy{Capacity: 2, MaxRunning: 2, MaxHeavy: 1, Weights: map[string]int{"heavy": 2, "light": 1}, AgingInterval: "10ms"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	light, err := Acquire(ctx, dir, p, "same", "light", "normal")
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan *Lease, 1)
	fail := make(chan error, 1)
	go func() {
		lease, err := Acquire(ctx, dir, p, "same", "heavy", "normal")
		if err != nil {
			fail <- err
			return
		}
		acquired <- lease
	}()
	for {
		entries, err := Status(ctx, dir, "same")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, e := range entries {
			if e.State == "waiting" && e.Class == "heavy" {
				found = true
			}
		}
		if found {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("heavy not waiting")
		case <-time.After(10 * time.Millisecond):
		}
	}
	time.Sleep(30 * time.Millisecond)
	wait, stop := context.WithTimeout(ctx, 150*time.Millisecond)
	defer stop()
	if _, err := Acquire(wait, dir, p, "same", "light", "normal"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("light should wait for aged heavy: %v", err)
	}
	if err = light.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case h := <-acquired:
		if err = h.Complete(ctx); err != nil {
			t.Fatal(err)
		}
	case err = <-fail:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("heavy starved")
	}
}

func TestIdleReservationAndLightPeerOrder(t *testing.T) {
	if !stableBoot(bootID()) {
		t.Skip("single-worker coexistence requires boot identity")
	}
	for _, tc := range []struct {
		name                  string
		idleOnly, aged, admit bool
	}{
		{name: "fresh exclusive allows backfill", idleOnly: true, admit: true},
		{name: "aged exclusive reserves next turn", idleOnly: true, aged: true},
		{name: "earlier peer has the second slot"},
	} {
		run := func(t *testing.T) {
			dir, p := shareDir(t), sharePolicy()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			direct := Share{RequireIdle: true, InteractiveWarning: true}
			peer, err := AcquireShare(ctx, dir, p, "same", "light", "interactive", direct)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := peer.Complete(ctx); err != nil {
					t.Error(err)
				}
			}()
			// Hold the earlier waiter's lock without polling, so the later
			// caller observes a stable turn rather than racing its acquisition.
			earlier := entry{ID: strings.Repeat("a", 32), Policy: "same", State: "waiting",
				Class: "light", Priority: "interactive", QueuedAt: time.Now().Add(-time.Second),
				IdleOnly: tc.idleOnly, InteractiveWarning: !tc.idleOnly, PreferIdle: !tc.idleOnly}
			if tc.aged {
				earlier.QueuedAt = earlier.QueuedAt.Add(-time.Minute)
			}
			f, err := openPrivateRegular(filepath.Join(dir, earlier.ID+".lock"), os.O_CREATE|os.O_EXCL|os.O_RDWR)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := f.Close(); err != nil {
					t.Error(err)
				}
			}()
			if err := tryLock(f); err != nil {
				t.Fatal(err)
			}
			if err := writeEntry(dir, earlier); err != nil {
				t.Fatal(err)
			}
			// Expire between 100 ms polls, never at a state-lock boundary.
			wait, stop := context.WithTimeout(ctx, 250*time.Millisecond)
			defer stop()
			next, err := AcquireShare(wait, dir, p, "same", "light", "interactive", direct)
			if next != nil {
				if closeErr := next.Complete(ctx); closeErr != nil {
					t.Fatal(closeErr)
				}
			}
			if tc.admit {
				if err != nil || next == nil {
					t.Fatalf("expected light backfill: %v", err)
				}
			} else if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "another waiting task or reserved capacity") {
				t.Fatalf("expected order or reservation wait, got %v", err)
			}
		}
		t.Run(tc.name, func(t *testing.T) { synctest.Test(t, run) })
	}
}

func TestIdleTurnPrefersWarningLimitedChecksWithoutStarvingPeers(t *testing.T) {
	now := time.Now()
	rank := map[string]int{"background": 0, "normal": 1, "interactive": 2}
	heavy := entry{ID: "heavy", Class: "heavy", Priority: "interactive", QueuedAt: now.Add(-time.Second)}
	check := entry{ID: "check", Class: "light", Priority: "interactive", QueuedAt: now, PreferIdle: true}
	for _, tc := range []struct {
		name   string
		idle   bool
		change func(*entry, *entry)
		want   string
	}{
		{"idle", true, nil, "check"},
		{"busy", false, nil, "heavy"},
		{"legacy", true, func(_, c *entry) { c.PreferIdle = false }, "heavy"},
		{"queue", true, func(_, c *entry) { c.Pool = QueuePool }, "heavy"},
		{"ordinary", true, func(_, c *entry) { c.Priority = "normal" }, "heavy"},
		{"heavy", true, func(_, c *entry) { c.Class = "heavy" }, "heavy"},
		{"aged", true, func(h, _ *entry) { h.QueuedAt = now.Add(-time.Minute) }, "heavy"},
		{"promoted", true, func(h, _ *entry) { h.Priority = "background"; h.QueuedAt = now.Add(-2 * time.Minute) }, "heavy"},
		{"fifo", true, func(h, _ *entry) { h.Class = "light"; h.PreferIdle = true }, "heavy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			waiting := []entry{check, heavy}
			if tc.change != nil {
				tc.change(&waiting[1], &waiting[0])
			}
			orderWaiters(waiting, rank, now, time.Minute, tc.idle)
			if waiting[0].ID != tc.want {
				t.Fatalf("first = %s, want %s", waiting[0].ID, tc.want)
			}
		})
	}
}
