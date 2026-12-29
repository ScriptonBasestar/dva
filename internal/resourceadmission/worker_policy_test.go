//go:build darwin || linux || freebsd || netbsd || openbsd

package resourceadmission

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestWorkerPolicyCompatibility(t *testing.T) {
	old, next := sharePolicy(), sharePolicy()
	old.WorkerLimits = map[string]int{"heavy": 10, "light": 1}
	next.WorkerLimits = map[string]int{"heavy": 4, "light": 1}
	before, err := old.fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	after, err := next.fingerprint()
	if err != nil || before == after {
		t.Fatalf("worker provenance lost: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dir := shareDir(t)
	first, err := Acquire(ctx, dir, old, before, "heavy", "normal")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Complete(ctx) }()
	second, err := Acquire(ctx, dir, next, after, "light", "normal")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Complete(ctx) }()
	for _, p := range []Policy{old, next} {
		digest, err := p.fingerprint()
		if err != nil {
			t.Fatal(err)
		}
		if rows, err := StatusForPolicy(ctx, dir, p, digest); err != nil || len(rows) != 2 {
			t.Fatalf("mixed status: %+v %v", rows, err)
		}
	}
	if _, err := Status(ctx, dir, before); !errors.Is(err, ErrPolicyMismatch) {
		t.Fatalf("strict lookup: %v", err)
	}
	next.MaxHeavy++
	changed, err := next.fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(ctx, dir, next, changed, "light", "normal"); !errors.Is(err, ErrPolicyMismatch) {
		t.Fatalf("incompatible concurrency: %v", err)
	}
}

func TestWorkerPolicyRequiresEvidence(t *testing.T) {
	p := sharePolicy()
	before, err := p.fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	p.WorkerLimits = map[string]int{"heavy": 4}
	after, err := p.fingerprint()
	if err != nil {
		t.Fatal(err)
	}
	e := entry{Policy: before}
	if e.compatible(&p, after) {
		t.Fatal("legacy claim lacks evidence")
	}
	e.WorkerLimits = &map[string]int{}
	if !e.compatible(&p, after) {
		t.Fatal("uncapped claim should be compatible")
	}
	e.WorkerLimits = &map[string]int{"heavy": 9}
	if e.compatible(&p, after) {
		t.Fatal("unbound limits accepted")
	}
}

func TestBackgroundHeavyLimit(t *testing.T) {
	p := Policy{WorkerLimits: map[string]int{"heavy": 14, "light": 1, "background_heavy": 2}}
	for _, tc := range []struct {
		class, priority string
		cores, want     int
	}{
		{"heavy", "background", 0, 2}, {"heavy", "background", 9, 2}, {"heavy", "background", 1, 1},
		{"heavy", "interactive", 0, 14}, {"heavy", "normal", 9, 9}, {"light", "background", 0, 1},
	} {
		if got := p.WorkerLimit(tc.class, tc.priority, tc.cores); got != tc.want {
			t.Errorf("%+v: got %d", tc, got)
		}
	}
	delete(p.WorkerLimits, "heavy")
	if got := p.WorkerLimit("heavy", "background", 0); got != 2 {
		t.Errorf("standalone cap: %d", got)
	}
	p.WorkerLimits["heavy"] = 1
	if got := p.WorkerLimit("heavy", "background", 0); got != 1 {
		t.Errorf("smaller class cap: %d", got)
	}
	delete(p.WorkerLimits, "background_heavy")
	if got := p.WorkerLimit("heavy", "background", 0); got != 1 {
		t.Errorf("legacy policy: %d", got)
	}
}
