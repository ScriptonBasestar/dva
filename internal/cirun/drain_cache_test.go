//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCargoTerminalAndHeld(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("secure CI receipt reading is supported only on macOS and Linux")
	}
	t.Parallel()
	f := newIntakeFixture(t, nil)
	r := f.recorded(t, IntakeRequest{Dir: f.root, Head: headOf(t, f.root), Profile: "full"})
	at := time.Now().UTC()
	receipts := filepath.Join(t.TempDir(), "ci")
	if err := os.Mkdir(receipts, 0700); err != nil {
		t.Fatal(err)
	}
	id := "abc0123456789defabc0123456789def"
	applyResult(&r, drainResult{State: RequestUnknown, Reason: ReasonWindowBoundary, Counted: true, Receipt: filepath.Join(receipts, id+".json")}, 3, at)
	for i := range maxDrainAttemptLines + 1 {
		r.recordDecision(at.Add(time.Duration(i+1)*time.Millisecond), []string{"cpu", "memory"}[i%2], "", nil, holdPressure)
	}
	if len(r.DrainAttempts) != maxDrainAttemptLines || !r.DrainAttempts[0].At.After(at) {
		t.Fatal("expected interrupt line to rotate out")
	}
	clean := false
	prev := Report{ID: id, Status: "canceled", Steps: []StepReport{{StartedAt: at, Status: "canceled"}},
		Request:     &RequestObservation{ID: r.ID, Attempt: 1, Head: r.Head, Base: r.Base, RetryKey: "prior key"},
		Provenance:  &ReceiptProvenance{ProfileSHA256: "profile", Trigger: "queue_drain"},
		Attestation: Attestation{Available: true, Commit: r.Head, Before: "inputs", After: "inputs", Dirty: &clean}}
	if !provisionalCargo(prev, false) || !provisionalCargo(Report{}, true) {
		t.Fatal("lost interrupted or restored target before store transition")
	}
	data, err := json.Marshal(prev)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.Receipt, data, 0600); err != nil {
		t.Fatal(err)
	}
	if loaded, err := readResultReceipt(receipts, r.Receipt); err != nil || !cleanRetryInput(loaded) {
		t.Fatalf("invalid retry receipt fixture: %v", err)
	}
	if err := f.store.writeRecord(r); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.markRunning(r.ID, "lease", drainNote{}, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := f.store.revertPending(r.ID, ReasonContended, drainNote{}, at.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	pending, err := f.store.Get(r.ID)
	if err != nil || !interruptedAttempt(pending) {
		t.Fatalf("lost retry after rollback: %v", err)
	}
	applyResult(&pending, drainResult{State: RequestUnknown, Reason: "stale", Counted: true, Receipt: "other.json"}, 3, at.Add(time.Minute))
	if interruptedAttempt(pending) {
		t.Fatal("accepted older attempt")
	}
	d := drainer{receipts: receipts, paths: drainPaths{Drain: t.TempDir(), Store: f.store}}
	d.dirs = d.paths.dirs()
	slot := d.dirs.retrySlot(drainTreeHash(r.CommonDir), r.ID, "prior key")
	if err := os.Mkdir(slot.dir, 0700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(slot.dir, slot.key)
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, filepath.Join(target, "CACHEDIR.TAG"), "Signature: 8a477f597d28d172789f06886806bc55\n")
	outside := filepath.Join(t.TempDir(), "preserved")
	writeTreeFile(t, outside, "keep")
	if err := os.Symlink(outside, filepath.Join(target, "link")); err != nil {
		t.Fatal(err)
	}
	d.sweepCargoSlots()
	if !cargoArtifacts(target) {
		t.Fatal("lost target for pending window retry")
	}
	if _, err := f.store.Cancel(r.ID, "cancel after retry"); err != nil {
		t.Fatal(err)
	}
	d.sweepCargoSlots()
	if _, err := os.Stat(slot.dir); !os.IsNotExist(err) {
		t.Fatal("stale slot retained")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("followed symlink")
	}
}

func TestCargoRetrySlot(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	s := cargoRetrySlot{filepath.Join(base, "private"), "request", base}
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	if s.save() {
		t.Fatal("unmarked target accepted")
	}
	writeTreeFile(t, filepath.Join(target, "CACHEDIR.TAG"), "Signature: 8a477f597d28d172789f06886806bc55\n")
	writeTreeFile(t, filepath.Join(target, "object"), "built")
	if !s.save() {
		t.Fatal("cache not saved")
	}
	other := s
	other.key = "other"
	if other.restore() {
		t.Fatal("cross-request cache")
	}
	if err := os.Symlink(base, target); err != nil {
		t.Fatal(err)
	}
	if s.restore() {
		t.Fatal("overwrote symlink")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if !s.restore() {
		t.Fatal("cache not restored")
	}
	if data, err := os.ReadFile(filepath.Join(target, "object")); err != nil || string(data) != "built" {
		t.Fatal("artifact missing")
	}
}
