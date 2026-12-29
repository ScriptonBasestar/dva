//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func submitTestRecord(t *testing.T, s RequestStore, key string) QueueRequestRecord {
	t.Helper()
	res, err := s.submit(testRecord(key), false)
	if err != nil {
		t.Fatal(err)
	}
	return res.Record
}

func TestDrainFirstObservation(t *testing.T) {
	var r QueueRequestRecord
	at := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	for i := range 3 {
		r.recordDecision(at.Add(time.Duration(i)*time.Minute), "load", "", nil, "")
	}
	if len(r.DrainAttempts) != 1 || !r.DrainAttempts[0].FirstAt.Equal(at) {
		t.Fatalf("lost first observation: %+v", r.DrainAttempts)
	}
	r.recordDecision(at, "load", "", nil, "")
	r.recordDecision(at.Add(time.Hour), "load", "", nil, "")
	if !r.DrainAttempts[0].FirstAt.IsZero() {
		t.Fatal("invented a start after clock reversal")
	}
	r.DrainAttempts = []DrainAttempt{{At: at, Count: 4, Reason: "load"}}
	r.recordDecision(at.Add(time.Minute), "load", "", nil, "")
	if !r.DrainAttempts[0].FirstAt.IsZero() {
		t.Fatal("invented a start for a legacy record")
	}
}

func TestNoteDrainAttemptDedupesAndCaps(t *testing.T) {
	var r QueueRequestRecord
	at := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	r.recordDecision(at, "load_high", "", nil, "")
	r.recordDecision(at.Add(time.Minute), "load_high", "", map[string]string{"HOME": "/h"}, "")
	if len(r.DrainAttempts) != 1 || r.DrainAttempts[0].Count != 2 || !r.DrainAttempts[0].At.Equal(at.Add(time.Minute)) || r.DrainAttempts[0].Env["HOME"] != "/h" {
		t.Fatalf("same reason must update one line: %+v", r.DrainAttempts)
	}
	for i := range 30 {
		r.recordDecision(at, string(rune('a'+i%2))+"x", "", nil, "")
	}
	if len(r.DrainAttempts) != maxDrainAttemptLines {
		t.Fatalf("attempt log holds %d lines, want %d", len(r.DrainAttempts), maxDrainAttemptLines)
	}
}

// An attempt's detail is kept with its reason, replaced on a repeat, and
// bounded to maxDrainAttemptDetail bytes without splitting a rune.
func TestNoteDrainAttemptDetailIsBounded(t *testing.T) {
	var r QueueRequestRecord
	at := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	r.recordDecision(at, ReasonWorktreeRetained, "first", nil, "")
	r.recordDecision(at, ReasonWorktreeRetained, "second", nil, "")
	if len(r.DrainAttempts) != 1 || r.DrainAttempts[0].Detail != "second" {
		t.Fatalf("detail = %+v", r.DrainAttempts)
	}
	long := strings.Repeat("가", maxDrainAttemptDetail)
	r.recordDecision(at, ReasonFlightBusy, long, nil, "")
	got := r.DrainAttempts[len(r.DrainAttempts)-1].Detail
	if len(got) > maxDrainAttemptDetail || !utf8.ValidString(got) || !strings.HasPrefix(long, got) || got == "" {
		t.Fatalf("bounded detail: %d bytes, valid %v", len(got), utf8.ValidString(got))
	}
}

func TestRequestStoreDrainTransitions(t *testing.T) {
	s := newTestStore(t)
	rec := submitTestRecord(t, s, "k")
	at := time.Date(2026, 12, 5, 2, 0, 0, 0, time.UTC)
	est := RequestEstimate{Class: "heavy", Cores: 4}
	note := drainNote{Estimate: &est, Env: map[string]string{"PATH": "/bin"}}
	running, err := s.markRunning(rec.ID, "0123456789abcdef0123456789abcdef", note, at)
	if err != nil || running.State != RequestRunning || running.LeaseClaim == "" || running.DrainEstimate == nil || running.DrainEstimate.Cores != 4 {
		t.Fatalf("markRunning = %+v, %v", running, err)
	}
	if _, err := s.markRunning(rec.ID, "", drainNote{}, at); !isStoreError(err) {
		t.Fatalf("a running request must not be marked running again: %v", err)
	}
	if err := s.revertPending(rec.ID, ReasonContended, drainNote{}, at); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(rec.ID)
	if err != nil || got.State != RequestPending || got.LeaseClaim != "" || got.Attempts != 0 {
		t.Fatalf("revert = %+v, %v", got, err)
	}
	// unknown under max_attempts is pending again with the same ID, counted.
	got, err = s.recordResult(rec.ID, drainResult{State: RequestUnknown, Reason: "run_error", Counted: true}, 2, at)
	if err != nil || got.State != RequestPending || got.Attempts != 1 || !got.FinishedAt.IsZero() {
		t.Fatalf("first unknown = %+v, %v", got, err)
	}
	got, err = s.recordResult(rec.ID, drainResult{State: RequestUnknown, Reason: "run_error", Counted: true}, 2, at.Add(time.Hour))
	if err != nil || got.State != RequestUnknown || got.Attempts != 2 || !got.FinishedAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("unknown at the limit = %+v, %v", got, err)
	}
}

func TestRetryQueueOrderPersistsAcrossStoreReopen(t *testing.T) {
	s := newTestStore(t)
	a := submitTestRecord(t, s, "first")
	b := submitTestRecord(t, s, "second")
	retryAt := b.RequestedAt.Add(time.Minute)
	if _, err := s.recordResult(a.ID, drainResult{State: RequestUnknown, Reason: "timeout", Counted: true}, 3, retryAt); err != nil {
		t.Fatal(err)
	}
	if err := s.noteAttempt(a.ID, ReasonFlightBusy, drainNote{}, retryAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.revertPending(a.ID, ReasonContended, drainNote{}, retryAt.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.recordResult(a.ID, drainResult{State: RequestUnknown, Reason: "uncounted"}, 3, retryAt.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	reopened := RequestStore{Dir: s.Dir}
	records, err := reopened.List(false)
	if err != nil || len(records) != 2 {
		t.Fatalf("reopened list = %+v, %v", records, err)
	}
	if records[0].ID != a.ID || records[1].ID != b.ID {
		t.Fatalf("inventory order changed: %+v", records)
	}
	if !records[0].RequestedAt.Equal(a.RequestedAt) || !records[0].RetryQueuedAt.Equal(retryAt) || !records[1].RetryQueuedAt.IsZero() {
		t.Fatalf("stored timestamps = %+v", records)
	}
	legacyBytes, err := os.ReadFile(filepath.Join(s.Dir, b.ID+".json"))
	if err != nil || strings.Contains(string(legacyBytes), `"retry_queued_at"`) {
		t.Fatalf("old-style record contains retry timestamp: %s, %v", legacyBytes, err)
	}
	updatedBytes, err := os.ReadFile(filepath.Join(s.Dir, a.ID+".json"))
	var legacyReader struct {
		ID string `json:"request_id"`
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(updatedBytes, &legacyReader); err != nil || legacyReader.ID != a.ID {
		t.Fatalf("legacy JSON decoding = %+v, %v", legacyReader, err)
	}
	ordered := orderPending(records, time.Time{})
	if ordered[0].ID != b.ID || ordered[1].ID != a.ID {
		t.Fatalf("retry queue order = %+v", ordered)
	}
}

func TestRequestStoreJoinedIsNotCounted(t *testing.T) {
	s := newTestStore(t)
	rec := submitTestRecord(t, s, "k")
	got, err := s.recordResult(rec.ID, drainResult{State: RequestPass, Reason: ReasonJoined, Receipt: "/r.json"}, 3, time.Now())
	if err != nil || got.State != RequestPass || got.Attempts != 0 || got.Receipt != "/r.json" || got.FinishedAt.IsZero() {
		t.Fatalf("joined = %+v, %v", got, err)
	}
}

func TestRequestStoreUpdateOfRemovedRecordIsStoreError(t *testing.T) {
	s := newTestStore(t)
	rec := submitTestRecord(t, s, "k")
	if err := os.Remove(filepath.Join(s.Dir, rec.ID+".json")); err != nil {
		t.Fatal(err)
	}
	if err := s.noteAttempt(rec.ID, "load_high", drainNote{}, time.Now()); !isStoreError(err) {
		t.Fatalf("noteAttempt on a removed record = %v, want a store error", err)
	}
}

func TestRequestStoreRecoverLost(t *testing.T) {
	s := newTestStore(t)
	a := submitTestRecord(t, s, "a")
	b := submitTestRecord(t, s, "b")
	at := time.Now()
	for _, id := range []string{a.ID, b.ID} {
		if _, err := s.markRunning(id, "", drainNote{}, at); err != nil {
			t.Fatal(err)
		}
	}
	// b is on its last attempt.
	if _, err := s.update(b.ID, func(r *QueueRequestRecord) error { r.Attempts = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	planned, err := s.recoverLost(2, at, false)
	if err != nil || len(planned) != 2 {
		t.Fatalf("plan = %+v, %v", planned, err)
	}
	if got, _ := s.Get(a.ID); got.State != RequestRunning {
		t.Fatalf("a dry run changed %s to %s", a.ID, got.State)
	}
	if _, err := s.recoverLost(2, at, true); err != nil {
		t.Fatal(err)
	}
	gotA, _ := s.Get(a.ID)
	gotB, _ := s.Get(b.ID)
	if gotA.State != RequestPending || gotA.Attempts != 1 || gotA.Reason != ReasonDrainLost {
		t.Fatalf("a = %+v", gotA)
	}
	if !gotA.RetryQueuedAt.Equal(at) || !planned[0].RetryQueuedAt.Equal(at) {
		t.Fatalf("recovery time was not preserved: planned=%+v stored=%+v", planned, gotA)
	}
	if gotB.State != RequestUnknown || gotB.Attempts != 2 || gotB.FinishedAt.IsZero() {
		t.Fatalf("b = %+v", gotB)
	}
}

func TestRequestStorePurgeFinished(t *testing.T) {
	s := newTestStore(t)
	old := submitTestRecord(t, s, "old")
	fresh := submitTestRecord(t, s, "fresh")
	live := submitTestRecord(t, s, "live")
	now := time.Now()
	if _, err := s.recordResult(old.ID, drainResult{State: RequestFail, Reason: "failed"}, 1, now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.recordResult(fresh.ID, drainResult{State: RequestFail, Reason: "failed"}, 1, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n, err := s.purgeFinished(24*time.Hour, now, false); err != nil || n != 1 {
		t.Fatalf("plan purge = %d, %v", n, err)
	}
	if n, err := s.purgeFinished(24*time.Hour, now, true); err != nil || n != 1 {
		t.Fatalf("purge = %d, %v", n, err)
	}
	if _, err := s.Get(old.ID); err == nil {
		t.Fatal("the old finished record must be purged")
	}
	for _, id := range []string{fresh.ID, live.ID} {
		if _, err := s.Get(id); err != nil {
			t.Fatalf("%s must stay: %v", id, err)
		}
	}
}
