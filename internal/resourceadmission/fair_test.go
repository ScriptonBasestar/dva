package resourceadmission

import (
	"context"
	"testing"
	"time"
)

func TestLightTurnOrdering(t *testing.T) {
	now := time.Now()
	i := entry{ID: "interactive", Class: "light", Priority: "interactive", QueuedAt: now}
	q := entry{ID: "queue", Class: "light", Priority: "background", Pool: QueuePool, QueueSince: now, QueuedAt: now}
	barrier := entry{ID: "heavy", Class: "heavy", QueuedAt: now.Add(-time.Minute)}
	idle := q
	idle.IdleOnly = true
	for _, tc := range []struct {
		name  string
		rows  []entry
		turns int
		first string
	}{
		{"fresh", []entry{i, q}, 1, i.ID},
		{"burst", []entry{i, i, q}, 2, q.ID},
		{"no demand", []entry{i, i}, 2, i.ID},
		{"reservation", []entry{i, barrier, q}, 2, i.ID},
		{"idle", []entry{i, idle}, 2, i.ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lightOrder(tc.rows, now, time.Minute, tc.turns, false, func(entry) bool { return true })
			if tc.rows[0].ID != tc.first {
				t.Fatalf("%+v", tc.rows)
			}
		})
	}
}

func TestIdleTurnAndUnavailableHeavy(t *testing.T) {
	now := time.Now()
	direct := entry{Class: "light", Priority: "interactive", QueuedAt: now}
	q := entry{Class: "light", Priority: "background", Pool: QueuePool, QueueSince: now, QueuedAt: now}
	h := entry{Class: "heavy", QueuedAt: now.Add(-time.Hour)}
	for _, idle := range []bool{true, false} {
		q.IdleOnly = idle
		rows := []entry{direct, h, q}
		lightOrder(rows, now, time.Minute, 2, idle, func(e entry) bool { return e.Class != "heavy" })
		if !rows[0].queuedLight() {
			t.Fatal(rows)
		}
	}
}

func TestLightTurnsSurviveRelease(t *testing.T) {
	withCPUs(t, 20)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dir, p := shareDir(t), sharePolicy()
	for range 3 {
		l, err := Acquire(ctx, dir, p, "p", "light", "interactive")
		if err != nil {
			t.Fatal(err)
		}
		if err = l.Complete(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if lightTurns(dir) != 2 {
		t.Fatal("burst not bounded")
	}
	since := time.Now().UTC().Add(-time.Minute)
	l, err := AcquireShare(ctx, dir, p, "p", "light", "background", Share{Pool: QueuePool, Cores: 1, QueueSince: since})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Status(ctx, dir, "p")
	if err != nil || len(rows) != 1 || !rows[0].QueuedAt.Equal(since) || lightTurns(dir) != 0 {
		t.Fatalf("%+v %v", rows, err)
	}
	if err = l.Complete(ctx); err != nil {
		t.Fatal(err)
	}
}
