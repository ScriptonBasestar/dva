package cirun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const trackerRecordRunID = "0123456789abcdef0123456789abcdef"

func TestRecordTrackerAddsOnlyTheTrackerField(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	report := Report{
		ID: trackerRecordRunID, Root: dir, Profile: "full", Status: "failed", Error: "exit status 2",
		StartedAt:  time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC),
		FinishedAt: time.Date(2026, 12, 8, 1, 2, 3, 0, time.UTC),
		Steps:      []StepReport{{Name: "unit", Status: "failed"}},
	}
	if err := writeReport(dir, report); err != nil {
		t.Fatal(err)
	}
	old, err := ReadRun(context.Background(), dir, trackerRecordRunID)
	if err != nil || old.Tracker != nil {
		t.Fatalf("receipt without a tracker field: tracker = %+v, error = %v", old.Tracker, err)
	}
	record := TrackerRecord{
		Items:  []TrackerItem{{Fingerprint: "v1-a", Outcome: "created", ID: "1", URL: "https://tracker.example/items/1"}},
		Errors: []TrackerError{{Fingerprint: "v1-b", Kind: "auth", Message: "refused"}},
	}
	if err := RecordTracker(dir, trackerRecordRunID, record); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(context.Background(), dir, trackerRecordRunID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Tracker == nil || len(got.Tracker.Items) != 1 || got.Tracker.Items[0] != record.Items[0] ||
		len(got.Tracker.Errors) != 1 || got.Tracker.Errors[0] != record.Errors[0] {
		t.Fatalf("tracker = %+v", got.Tracker)
	}
	if got.Status != old.Status || got.Error != old.Error || !got.FinishedAt.Equal(old.FinishedAt) || len(got.Steps) != len(old.Steps) {
		t.Errorf("receipt changed beyond the tracker field: %+v", got)
	}
}

func TestRecordTrackerLeavesAnUnfinishedReceiptAlone(t *testing.T) {
	dir := t.TempDir()
	if err := writeReport(dir, Report{ID: trackerRecordRunID, Root: dir, Status: "running"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, trackerRecordRunID+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := RecordTracker(dir, trackerRecordRunID, TrackerRecord{}); err == nil {
		t.Error("an unfinished receipt was rewritten")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Errorf("receipt changed: %v", err)
	}
	if err := RecordTracker(dir, "../escape", TrackerRecord{}); err == nil {
		t.Error("an invalid run id was accepted")
	}
}

func TestRecordTrackerKeepsTheChangeOfAnotherWriter(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	report := Report{ID: trackerRecordRunID, Root: dir, Status: "failed", FinishedAt: time.Date(2026, 12, 8, 1, 2, 3, 0, time.UTC)}
	if err := writeReport(dir, report); err != nil {
		t.Fatal(err)
	}
	lock, _, err := waitLock(context.Background(), dir, "tracker", "receipts")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- RecordTracker(dir, trackerRecordRunID, TrackerRecord{Items: []TrackerItem{{Fingerprint: "v1-aa", Outcome: "created"}}})
	}()
	select {
	case err := <-done:
		releaseLock(lock)
		t.Fatalf("recorded while another writer held the lock, error = %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	// A receipt that was read before the lock was taken would lose this change.
	report.Error = "changed by the other writer"
	err = writeReport(dir, report)
	releaseLock(lock)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(context.Background(), dir, trackerRecordRunID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Error != report.Error || got.Tracker == nil || len(got.Tracker.Items) != 1 {
		t.Errorf("one change is lost: error = %q, tracker = %+v", got.Error, got.Tracker)
	}
}

func TestReadLogBoundedRefusesWhatItCannotReadWhole(t *testing.T) {
	dir := t.TempDir()
	logs := filepath.Join(dir, "logs")
	if err := os.Mkdir(logs, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(logs, trackerRecordRunID+".log")
	if err := os.WriteFile(path, []byte("synthetic line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadLogBounded(dir, trackerRecordRunID, 1024); err != nil || string(data) != "synthetic line\n" {
		t.Fatalf("data = %q, error = %v", data, err)
	}
	if data, err := ReadLogBounded(dir, trackerRecordRunID, 4); err == nil || data != nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("oversized log: data = %q, error = %v", data, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("not a run log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Skip("symlinks are not available")
	}
	if data, err := ReadLogBounded(dir, trackerRecordRunID, 1024); err == nil || data != nil {
		t.Errorf("symlinked log: data = %q, error = %v", data, err)
	}
	for name, read := range map[string]func(string, string) ([]byte, error){"ReadLog": ReadLog, "ReadStoredLog": ReadStoredLog} {
		if data, err := read(dir, trackerRecordRunID); err == nil || data != nil {
			t.Errorf("%s of a symlink: data = %q, error = %v", name, data, err)
		}
	}
}
