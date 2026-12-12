//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"testing"
	"time"
)

func TestWaitingReceiptLiveness(t *testing.T) {
	state := t.TempDir()
	id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	f, err := holdWaitingLock(state, id)
	if err != nil {
		t.Fatal(err)
	}
	r := Report{ID: id, Root: state, Profile: "dev", Status: "waiting", StartedAt: time.Now(), Admission: &AdmissionObservation{Outcome: "waiting", WaitingLock: true}}
	if err = writeReport(state, r); err != nil {
		t.Fatal(err)
	}
	read := func() Report {
		t.Helper()
		all, err := Status(state)
		if err != nil || len(all) != 1 {
			t.Fatalf("%v %v", all, err)
		}
		return all[0]
	}
	if got := read(); got.Status != "waiting" || got.Admission.Liveness != "active" {
		t.Fatal(got.Status)
	}
	if err = unlock(f); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.Status != "stale" || got.Error != "waiting receipt has no active lock" || got.Admission.Liveness != "stale" {
		t.Fatalf("%+v", got)
	}
	r.Admission.WaitingLock = false
	if err = writeReport(state, r); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.Status != "waiting" || got.Admission.Liveness != "unknown" {
		t.Fatalf("legacy receipt: %+v", got)
	}
}
