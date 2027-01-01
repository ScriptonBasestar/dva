package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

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

// stubCIReports keeps tests away from the receipts of this host.
func stubCIReports(t *testing.T, reports ...cirun.Report) {
	t.Helper()
	old := listCIReports
	t.Cleanup(func() { listCIReports = old })
	listCIReports = func([]string) ([]cirun.Report, error) { return reports, nil }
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

func TestTrackerStatusEscapesControlCharacters(t *testing.T) {
	cmd := &cobra.Command{}
	var out strings.Builder
	cmd.SetOut(&out)
	report := &trackerStatusReport{
		Notes: []string{"note\x1b[2J"},
		Items: []trackerStatusItem{{
			Fingerprint: "v1-a", State: "open", ID: "1\n2", Subject: "단계 C:\\dir\u202e",
			Warnings: []string{"w\u009b"}, Error: &cirun.TrackerError{Kind: "auth", Message: "m\r"},
		}},
	}
	if err := report.write(cmd); err != nil {
		t.Fatal(err)
	}
	want := "note: note\\x1b[2J\nopen v1-a id=1\\n2 subject=단계 C:\\dir\\u202e\n  warning: w\\u009b\n  error: auth: m\\r\n"
	if out.String() != want {
		t.Errorf("output = %q, want %q", out.String(), want)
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
	older, newer := linkedRun(c.FileDir(), "1", "3"), linkedRun(c.FileDir(), "")
	newer.FinishedAt = older.FinishedAt.Add(1)
	stubCIReports(t, older, newer)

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
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(trackerTestCI), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir, config.ForCI())
	if err != nil {
		t.Fatal(err)
	}
	stubCIReports(t)

	_, err = runTrackerStatus(t, c, "", statusFingerprintA)

	if err == nil {
		t.Fatal("no error without a tracker block")
	}
}

func TestCIStatusWithTrackerAddsTheState(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "closed")
	without := t.TempDir()
	if err := os.WriteFile(filepath.Join(without, "dva.yml"), []byte(trackerTestCI), 0o600); err != nil {
		t.Fatal(err)
	}
	reports := []cirun.Report{
		linkedRun(c.FileDir(), "1"), linkedRun(without, "1"), linkedRun(without, "1"), failedTrackerRun(c.FileDir()),
	}
	withEnvPolicyGlobals(t, c, true)
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)

	attachTrackerStatus(cmd, []string{without}, reports)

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
	withEnvPolicyGlobals(t, c, true)
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)

	attachTrackerStatus(cmd, nil, reports)

	item := reports[0].Tracker.Items[0]
	if item.State != "" || item.LookupError == nil || item.LookupError.Kind != "auth" {
		t.Fatalf("item = %+v", item)
	}
	if strings.Contains(item.LookupError.Message, fakeTrackerToken) {
		t.Error("the error holds the token")
	}
}

// attachOneRoot asks for the state of the items of one receipt and returns the first item.
func attachOneRoot(t *testing.T, run cirun.Report, roots ...string) (cirun.TrackerItem, string) {
	t.Helper()
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)
	reports := []cirun.Report{run}
	attachTrackerStatus(cmd, roots, reports)
	return reports[0].Tracker.Items[0], stderr.String()
}

func wantNoTrackerCall(t *testing.T, state string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(state, "calls")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the tracker command ran: %v", err)
	}
}

// A receipt can name any directory, and reading it would run the command declared there.
func TestCIStatusWithTrackerSkipsAForeignRoot(t *testing.T) {
	current, _ := fakeTrackerConfig(t, "ok", "")
	foreign, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "open")
	withEnvPolicyGlobals(t, current, true)
	// --root selects a queued run by its request root, which says nothing about its Root.
	queued := linkedRun(foreign.FileDir(), "1")
	queued.Request = &cirun.RequestObservation{ID: "request", Root: current.FileDir()}

	reports := []cirun.Report{linkedRun(foreign.FileDir(), "1"), queued}
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)
	attachTrackerStatus(cmd, []string{current.FileDir()}, reports)

	for _, run := range reports {
		if item := run.Tracker.Items[0]; item.State != "" || item.LookupError != nil {
			t.Errorf("item = %+v", item)
		}
	}
	if n := strings.Count(stderr.String(), "warning: no status for the items of "); n != 1 || !strings.Contains(stderr.String(), foreign.FileDir()) {
		t.Errorf("stderr:\n%s", stderr.String())
	}
	wantNoTrackerCall(t, state)

	// The same root runs once the user names it, also through a symlink.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(foreign.FileDir(), link); err != nil {
		t.Fatal(err)
	}
	item, warnings := attachOneRoot(t, queued, link)
	if item.State != "open" {
		t.Errorf("item = %+v, stderr:\n%s", item, warnings)
	}
	if calls := readFake(t, state, "calls"); calls == "" {
		t.Error("the tracker command did not run")
	}
}

func TestCIStatusWithTrackerSkipsARootItCannotResolve(t *testing.T) {
	current, state := fakeTrackerConfig(t, "ok", "")
	withEnvPolicyGlobals(t, current, true)
	missing := filepath.Join(t.TempDir(), "gone")

	// "." is the current directory of this process, which is no receipt's business.
	for _, root := range []string{missing, "."} {
		item, warnings := attachOneRoot(t, linkedRun(root, "1"), root)
		if item.State != "" || item.LookupError != nil || !strings.Contains(warnings, "skipped, ") {
			t.Errorf("root %q: item = %+v, stderr:\n%s", root, item, warnings)
		}
	}
	wantNoTrackerCall(t, state)
}

func TestCIStatusWithTrackerReadsADeclaredSubproject(t *testing.T) {
	child, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "closed")
	// The directories of t.TempDir are siblings.
	parent, _ := fakeTrackerConfig(t, "ok", "subprojects:\n  child:\n    path: ../"+filepath.Base(child.FileDir())+"\n")
	withEnvPolicyGlobals(t, parent, true)

	item, warnings := attachOneRoot(t, linkedRun(child.FileDir(), "1"))

	if item.State != "closed" {
		t.Errorf("item = %+v, stderr:\n%s", item, warnings)
	}
}

// A child run without a failed step has nothing to look up, and the block of the root is not asked.
func TestTrackerStatusOfARunWithoutFailuresSucceeds(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	run := failedTrackerRun(c.FileDir())
	run.Status, run.Steps = "passed", nil
	stubTrackerRun(t, run, "", nil)

	report, err := runTrackerStatus(t, c, trackerTestRunID, "")

	if err != nil || len(report.Items) != 0 {
		t.Fatalf("report = %+v, err = %v", report, err)
	}
	if _, err := os.Stat(filepath.Join(state, "calls")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the tracker was contacted: %v", err)
	}
}

// Without --with-tracker, ci status reads no config: a broken one changes nothing and the
// tracker of a good one is not run.
func TestCIStatusReadsNoConfigWithoutTheFlag(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "open")
	foreign, foreignState := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, foreignState, "1", "open")
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, "dva.yml"), []byte("tracker: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, _, err := ciCmd.Find([]string{"status"})
	if err != nil {
		t.Fatal(err)
	}
	flag, rootFlag := status.Flags().Lookup("with-tracker"), status.Flags().Lookup("root")
	var stderr bytes.Buffer
	status.SetErr(&stderr)
	t.Cleanup(func() {
		status.SetErr(nil)
		_ = flag.Value.Set("false")
		flag.Changed = false
		_ = rootFlag.Value.(pflag.SliceValue).Replace(nil)
		rootFlag.Changed = false
	})
	run := func() (string, error) {
		stderr.Reset()
		stubCIReports(t, linkedRun(c.FileDir(), "1"), linkedRun(broken, "1"), linkedRun(foreign.FileDir(), "1"))
		withEnvPolicyGlobals(t, c, true)
		var err error
		out := captureStdout(t, func() { err = status.RunE(status, nil) })
		return out, err
	}

	out, err := run()
	if err != nil || strings.Contains(out, `"state"`) || stderr.Len() != 0 {
		t.Fatalf("err = %v, out = %s, stderr = %s", err, out, stderr.String())
	}
	wantNoTrackerCall(t, state)
	wantNoTrackerCall(t, foreignState)

	if err := status.Flags().Set("with-tracker", "true"); err != nil {
		t.Fatal(err)
	}
	out, err = run()
	if err != nil || !strings.Contains(out, `"state"`) {
		t.Fatalf("err = %v, out = %s", err, out)
	}
	if n := strings.Count(stderr.String(), "warning: no status for the items of "); n != 2 {
		t.Errorf("%d warnings:\n%s", n, stderr.String())
	}
	wantNoTrackerCall(t, foreignState)

	for _, root := range []string{broken, foreign.FileDir()} {
		if err := status.Flags().Set("root", root); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = run(); err != nil {
		t.Fatal(err)
	}
	// The broken config is now read, and reported as what it is.
	if n := strings.Count(stderr.String(), "warning: no status for the items of "); n != 1 || strings.Contains(stderr.String(), "skipped, ") {
		t.Errorf("stderr:\n%s", stderr.String())
	}
	if calls := readFake(t, foreignState, "calls"); calls == "" {
		t.Error("--root did not reach the tracker")
	}
}
