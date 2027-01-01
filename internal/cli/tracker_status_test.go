package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
)

const (
	statusFingerprintA = "v1-aaaaaaaaaaaaaaaaaaaaaaaa"
	statusFingerprintB = "v1-bbbbbbbbbbbbbbbbbbbbbbbb"
)

func setFakeItem(t *testing.T, state, id, value string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(state, id), []byte(value+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// linkedRun is a failed run whose receipt names one item per id.
func linkedRun(root string, ids ...string) cirun.Report {
	run := failedTrackerRun(root)
	fingerprints := []string{statusFingerprintA, statusFingerprintB}
	record := &cirun.TrackerRecord{}
	for i, id := range ids {
		record.Items = append(record.Items, cirun.TrackerItem{Fingerprint: fingerprints[i], Outcome: "created", ID: id})
	}
	run.Tracker = record
	return run
}

func runTrackerStatus(t *testing.T, c *config.Config, runID, fingerprint string) (trackerStatusReport, error) {
	t.Helper()
	withEnvPolicyGlobals(t, c, true)
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	err := showTrackerStatus(t.Context(), cmd, c, runID, fingerprint)
	var report trackerStatusReport
	if out.Len() > 0 {
		if decodeErr := json.Unmarshal(out.Bytes(), &report); decodeErr != nil {
			t.Fatalf("output = %q: %v", out.String(), decodeErr)
		}
	}
	if strings.Contains(out.String(), fakeTrackerToken) {
		t.Error("the output holds the token")
	}
	return report, err
}

func TestTrackerStatusReadsTheRecordedID(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "2", "closed")
	stubTrackerRun(t, linkedRun(c.FileDir(), "2"), "", nil)

	report, err := runTrackerStatus(t, c, trackerTestRunID, "")

	if err != nil || len(report.Items) != 1 || report.Items[0].State != "closed" || report.Items[0].ID != "2" {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	if calls := readFake(t, state, "calls"); strings.Contains(calls, "find") {
		t.Errorf("calls = %q", calls)
	}
}

func TestTrackerStatusFindsByFingerprintWhenTheIDIsGone(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "open")
	stubTrackerRun(t, linkedRun(c.FileDir(), "4"), "", nil)

	report, err := runTrackerStatus(t, c, trackerTestRunID, "")

	if err != nil || len(report.Items) != 1 || report.Items[0].ID != "1" || report.Items[0].State != "open" {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
}

// A receipt is a local file, so its id must not turn into an option of the tracker command.
func TestTrackerStatusDoesNotPassAnOptionAsAnID(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	stubTrackerRun(t, linkedRun(c.FileDir(), "--all"), "", nil)

	report, err := runTrackerStatus(t, c, trackerTestRunID, "")

	if err != nil || len(report.Items) != 1 || report.Items[0].State != trackerStateNotFound {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	if calls := readFake(t, state, "calls"); strings.Contains(calls, "status") {
		t.Errorf("calls = %q", calls)
	}
}

// Another machine may have filed the item: the run that recorded none still finds it.
func TestTrackerStatusComputesTheFingerprintsOfARun(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "ok", trackerTestEvents+trackerTestCI)
	stubRecordTracker(t, nil)
	run := failedTrackerRun(c.FileDir())
	stubTrackerRun(t, run, "synthetic log line\n", nil)
	sent := run
	runCIReporter(t, c, reportSend, "full", &sent, false)
	if sent.Tracker == nil || len(sent.Tracker.Items) != 2 {
		t.Fatalf("sent = %+v", sent.Tracker)
	}

	report, err := runTrackerStatus(t, c, trackerTestRunID, "")

	if err != nil || len(report.Items) != 2 {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	for i, item := range report.Items {
		if item.Fingerprint != sent.Tracker.Items[i].Fingerprint || item.State != "open" {
			t.Errorf("item %d = %+v, sent %+v", i, item, sent.Tracker.Items[i])
		}
	}
}

func TestTrackerStatusShowsAnErrorOnItsItemAlone(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "open")
	setFakeItem(t, state, "2", "neither")
	stubTrackerRun(t, linkedRun(c.FileDir(), "1", "2"), "", nil)

	report, err := runTrackerStatus(t, c, trackerTestRunID, "")

	if err == nil || len(report.Items) != 2 {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	if report.Items[0].State != "open" || report.Items[0].Error != nil {
		t.Errorf("first = %+v", report.Items[0])
	}
	if second := report.Items[1]; second.State != "" || second.Error == nil || second.Error.Kind != "protocol" {
		t.Errorf("second = %+v", second)
	}
}

func TestTrackerStatusFailsWithoutAccess(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "auth", "")
	stubTrackerRun(t, linkedRun(c.FileDir(), "1"), "", nil)

	report, err := runTrackerStatus(t, c, trackerTestRunID, "")

	if err == nil || len(report.Items) != 1 || report.Items[0].Error == nil || report.Items[0].Error.Kind != "auth" {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
}

func TestTrackerStatusListsTheReceiptsNewestIDFirst(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "open")
	old := listTrackerRuns
	t.Cleanup(func() { listTrackerRuns = old })
	older, newer := linkedRun(c.FileDir(), "1", "3"), linkedRun(c.FileDir(), "")
	newer.FinishedAt = older.FinishedAt.Add(1)
	listTrackerRuns = func([]string) ([]cirun.Report, error) { return []cirun.Report{older, newer}, nil }

	report, err := runTrackerStatus(t, c, "", "")

	// One entry per fingerprint. The newer receipt has no id, so the older one supplies it.
	if err != nil || len(report.Items) != 2 || report.Items[0].Fingerprint != statusFingerprintA || report.Items[0].ID != "1" {
		t.Fatalf("report = %+v, err = %v", report, err)
	}

	one, err := runTrackerStatus(t, c, "", statusFingerprintB)
	if err != nil || len(one.Items) != 1 || one.Items[0].Fingerprint != statusFingerprintB {
		t.Fatalf("report = %+v, err = %v", one, err)
	}
}

func TestTrackerStatusNeedsATrackerBlock(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte("version: \"1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir, config.ForCI())
	if err != nil {
		t.Fatal(err)
	}

	_, err = runTrackerStatus(t, c, "", statusFingerprintA)

	if err == nil {
		t.Fatal("no error without a tracker block")
	}
}

func TestCIStatusWithTrackerAddsTheState(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "closed")
	without := t.TempDir()
	if err := os.WriteFile(filepath.Join(without, "dva.yml"), []byte("version: \"1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reports := []cirun.Report{
		linkedRun(c.FileDir(), "1"), linkedRun(without, "1"), linkedRun(without, "1"), failedTrackerRun(c.FileDir()),
	}
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)

	attachTrackerStatus(cmd, reports)

	if item := reports[0].Tracker.Items[0]; item.State != "closed" || item.URL == "" || item.LookupError != nil {
		t.Errorf("item = %+v, stderr:\n%s", item, stderr.String())
	}
	if item := reports[1].Tracker.Items[0]; item.State != "" || item.LookupError != nil {
		t.Errorf("item without a block = %+v", item)
	}
	if n := strings.Count(stderr.String(), "warning: no status for the items of "); n != 1 {
		t.Errorf("%d warnings for one root:\n%s", n, stderr.String())
	}
}

func TestCIStatusWithTrackerKeepsALookupErrorOnItsItem(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "auth", "")
	reports := []cirun.Report{linkedRun(c.FileDir(), "1")}
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)

	attachTrackerStatus(cmd, reports)

	item := reports[0].Tracker.Items[0]
	if item.State != "" || item.LookupError == nil || item.LookupError.Kind != "auth" {
		t.Fatalf("item = %+v", item)
	}
	if strings.Contains(item.LookupError.Message, fakeTrackerToken) {
		t.Error("the error holds the token")
	}
}
