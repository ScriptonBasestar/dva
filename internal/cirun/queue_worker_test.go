//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"runtime"
	"testing"
	"time"
)

func TestQueueWorkerRecordedOnClaimOnly(t *testing.T) {
	s := newTestStore(t)
	first, err := s.submit(testRecord("worker-claim"), false)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	if err := s.noteAttempt(first.Record.ID, "held", drainNote{}, at); err != nil {
		t.Fatal(err)
	}
	held, err := s.Get(first.Record.ID)
	if err != nil || len(held.DrainAttempts) != 1 || held.DrainAttempts[0].Worker != nil {
		t.Fatalf("held worker: %+v %v", held.DrainAttempts, err)
	}
	running, err := s.markRunning(first.Record.ID, "lease", drainNote{}, at.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	worker := running.DrainAttempts[len(running.DrainAttempts)-1].Worker
	if worker == nil || worker.Kind != "dva_drain" || worker.OS != runtime.GOOS ||
		worker.Arch != runtime.GOARCH || worker.ExecutorVersion == "" || worker.Attempt != 1 {
		t.Fatalf("worker: %+v", worker)
	}
	reloaded, err := s.Get(first.Record.ID)
	if err != nil || reloaded.DrainAttempts[len(reloaded.DrainAttempts)-1].Worker == nil {
		t.Fatalf("worker not persisted: %+v %v", reloaded.DrainAttempts, err)
	}
}
