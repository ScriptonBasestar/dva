package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// gapCI is a ci section with one step in the profile that trackerTestEvents lists.
func gapCI(timeout, run string) string {
	return fmt.Sprintf("ci:\n  profiles:\n    full:\n      timeout: %s\n      steps:\n        - {name: unit, run: %q}\n", timeout, run)
}

// gapFailedRun is a run with one failed step. The fake tracker matches every item to every
// fingerprint, so a second failed step would comment on the item of the first.
func gapFailedRun(root string) cirun.Report {
	run := failedTrackerRun(root)
	run.Steps = run.Steps[:2]
	return run
}

// gapUnsetenv removes variables for this test, since some count as present when they are empty.
func gapUnsetenv(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

// gapCICommand runs dva ci full, with --report when report is true.
func gapCICommand(t *testing.T, c *config.Config, report bool) (stderr string, err error) {
	t.Helper()
	// A test run can itself be a step of dva ci.
	gapUnsetenv(t, config.CIParentRunEnv, config.CICompositionEnv, ciSupervisorEnv,
		cirun.FederationEnv, cirun.ReceiptStoreEnv, "DVA_RESOURCE_SUPERVISED", "DVA_RESOURCE_POLICY", "DVA_DEADLINE")
	oldContext := ciCmd.Context()
	if oldContext == nil {
		oldContext = context.Background()
	}
	var buffer bytes.Buffer
	ciCmd.SetContext(context.Background())
	ciCmd.SetErr(&buffer)
	flag := ciCmd.Flags().Lookup("report")
	defer func() {
		ciCmd.SetContext(oldContext)
		ciCmd.SetErr(nil)
		ciReport, flag.Changed = "", false
	}()
	withEnvPolicyGlobals(t, c, false)
	if report {
		if err := ciCmd.Flags().Set("report", reportSend); err != nil {
			t.Fatal(err)
		}
	}
	captureStdout(t, func() { err = ciCmd.RunE(ciCmd, []string{"full"}) })
	return buffer.String(), err
}

// gapRealRuns lets dva ci run its steps, but keeps the receipts and logs in a directory of the
// test, which it returns.
func gapRealRuns(t *testing.T) string {
	t.Helper()
	receipts := t.TempDir()
	oldRun, oldRecord, oldLog := runCI, recordTracker, readTrackerLog
	t.Cleanup(func() { runCI, recordTracker, readTrackerLog = oldRun, oldRecord, oldLog })
	runCI = func(ctx context.Context, opts cirun.Options) (cirun.Report, error) {
		opts.StateDir = receipts
		return cirun.Run(ctx, opts)
	}
	recordTracker = func(id string, record cirun.TrackerRecord) error {
		return cirun.RecordTracker(receipts, id, record)
	}
	readTrackerLog = func(string) ([]byte, error) { return []byte("synthetic log line\n"), nil }
	return receipts
}

func gapOnlyReceipt(t *testing.T, receipts string) cirun.Report {
	t.Helper()
	reports, err := cirun.Status(receipts)
	if err != nil || len(reports) != 1 {
		t.Fatalf("%d receipts, err = %v", len(reports), err)
	}
	return reports[0]
}

func gapCountCalls(t *testing.T, state, operation string) int {
	t.Helper()
	count := 0
	for call := range strings.FieldsSeq(readFake(t, state, "calls")) {
		if call == operation {
			count++
		}
	}
	return count
}

// gapRequest decodes the last request of an operation, so that JSON escapes hide nothing.
func gapRequest(t *testing.T, state, operation string) (title, body string) {
	t.Helper()
	var request tracker.Request
	if err := json.Unmarshal([]byte(readFake(t, state, "stdin-"+operation)), &request); err != nil {
		t.Fatal(err)
	}
	if request.Title != nil {
		title = *request.Title
	}
	if request.Body != nil {
		body = *request.Body
	}
	return title, body
}

func TestGapCIWithoutReportContactsNothing(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", trackerTestEvents+trackerTestCI)
	records := stubRecordTracker(t, nil)
	run := gapFailedRun(c.FileDir())
	verdict := errors.New("synthetic verdict")
	oldRun := runCI
	t.Cleanup(func() { runCI = oldRun })
	runCI = func(context.Context, cirun.Options) (cirun.Report, error) { return run, verdict }

	stderr, err := gapCICommand(t, c, false)

	if !errors.Is(err, verdict) {
		t.Errorf("error = %v, want the verdict", err)
	}
	assertNoCalls(t, state)
	if len(*records) != 0 || strings.Contains(stderr, "tracker") {
		t.Errorf("recorded = %+v, stderr:\n%s", *records, stderr)
	}
}

func TestGapCIRecurrenceCommentsOnTheItem(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", trackerTestEvents+trackerTestCI)
	stubRecordTracker(t, nil)
	first, second := gapFailedRun(c.FileDir()), gapFailedRun(c.FileDir())
	second.ID = strings.Repeat("b", 32)
	stubTrackerRun(t, first, "synthetic log line\n", nil)

	runCIReporter(t, c, reportSend, "full", &first, false)
	stderr := runCIReporter(t, c, reportSend, "full", &second, false)

	if first.Tracker == nil || len(first.Tracker.Items) != 1 || second.Tracker == nil || len(second.Tracker.Items) != 1 {
		t.Fatalf("first = %+v, second = %+v, stderr:\n%s", first.Tracker, second.Tracker, stderr)
	}
	created, commented := first.Tracker.Items[0], second.Tracker.Items[0]
	if created.Outcome != "created" || commented.Outcome != "commented" || commented.ID != created.ID {
		t.Errorf("first = %+v, second = %+v", created, commented)
	}
	if creates, comments := gapCountCalls(t, state, "create"), gapCountCalls(t, state, "comment"); creates != 1 || comments != 1 {
		t.Errorf("%d creates and %d comments", creates, comments)
	}
	if _, body := gapRequest(t, state, "comment"); !strings.Contains(body, second.ID) {
		t.Errorf("the comment does not name the second run:\n%s", body)
	}
}

// The same failing profile gives one verdict, whatever the tracker answers.
func TestGapCIVerdictIsTheSameForEveryTrackerOutcome(t *testing.T) {
	ci := gapCI("1m", "exit 3")
	withTracker := func(mode string) func(*testing.T) *config.Config {
		return func(t *testing.T) *config.Config {
			c, _ := fakeTrackerConfig(t, mode, trackerTestEvents+ci)
			return c
		}
	}
	withoutTracker := func(t *testing.T) *config.Config {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(ci), 0o600); err != nil {
			t.Fatal(err)
		}
		c, err := config.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	type verdict struct{ err, status, message, step string }
	var want verdict
	for _, tt := range []struct {
		name   string
		config func(*testing.T) *config.Config
		report bool
		stderr string // proves that the case reached its tracker outcome
	}{
		{name: "no report", config: withTracker("ok")},
		{name: "tracker succeeds", config: withTracker("ok"), report: true, stderr: "created"},
		{name: "tracker fails", config: withTracker("auth"), report: true, stderr: "auth"},
		{name: "no tracker block", config: withoutTracker, report: true, stderr: "no tracker block"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.config(t)
			receipts := gapRealRuns(t)
			stderr, err := gapCICommand(t, c, tt.report)
			if err == nil {
				t.Fatal("the failing profile passed")
			}
			receipt := gapOnlyReceipt(t, receipts)
			if len(receipt.Steps) != 1 {
				t.Fatalf("steps = %+v", receipt.Steps)
			}
			got := verdict{err.Error(), receipt.Status, receipt.Error, receipt.Steps[0].Status}
			if got.status != "failed" {
				t.Errorf("receipt status = %q", got.status)
			}
			if !tt.report {
				want = got
			} else if got != want {
				t.Errorf("verdict = %+v, want %+v", got, want)
			}
			if !strings.Contains(stderr, tt.stderr) {
				t.Errorf("stderr has no %q:\n%s", tt.stderr, stderr)
			}
		})
	}
}

// gapObservedAdapter calls observe at the first contact with the tracker.
type gapObservedAdapter struct {
	tracker.Adapter
	observe func()
}

func (a gapObservedAdapter) Check(ctx context.Context, request tracker.Request) (tracker.CheckResult, error) {
	a.observe()
	return a.Adapter.Check(ctx, request)
}

func TestGapCIReportsAfterTheReceiptAndTheLock(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "ok", trackerTestEvents+gapCI("1m", "exit 3"))
	receipts, otherReceipts := gapRealRuns(t), t.TempDir()
	open := trackerAdapters[config.TrackerProviderCommand]
	t.Cleanup(func() { trackerAdapters[config.TrackerProviderCommand] = open })
	contacts := 0
	var seen []cirun.Report
	var seenErr, lockErr error
	trackerAdapters[config.TrackerProviderCommand] = func(c *config.Config) (tracker.Adapter, error) {
		adapter, err := open(c)
		if err != nil {
			return nil, err
		}
		return gapObservedAdapter{adapter, func() {
			contacts++
			seen, seenErr = cirun.Status(receipts)
			// Another run of the same root is refused while the first one holds its lock.
			_, lockErr = cirun.Run(context.Background(), cirun.Options{
				Root: c.FileDir(), ProfileName: "full", StateDir: otherReceipts, Env: os.Environ(),
				Profile: config.CIProfile{Timeout: "1m", Steps: []config.CIStep{{Name: "probe", Run: "true"}}},
			})
		}}, nil
	}

	stderr, err := gapCICommand(t, c, true)

	if err == nil || contacts != 1 {
		t.Fatalf("error = %v, %d contacts, stderr:\n%s", err, contacts, stderr)
	}
	if seenErr != nil || len(seen) != 1 {
		t.Fatalf("%d receipts at the first contact, err = %v", len(seen), seenErr)
	}
	if seen[0].Status != "failed" || seen[0].FinishedAt.IsZero() || seen[0].Tracker != nil {
		t.Errorf("receipt at the first contact: status = %q, finished = %v, tracker = %+v", seen[0].Status, seen[0].FinishedAt, seen[0].Tracker)
	}
	if lockErr != nil {
		t.Errorf("a run of the same root during the report: %v", lockErr)
	}
	if receipt := gapOnlyReceipt(t, receipts); receipt.Tracker == nil || len(receipt.Tracker.Items) != 1 {
		t.Errorf("receipt after the report: tracker = %+v", receipt.Tracker)
	}
}

// The deadline of the profile is over when the report starts, and does not end the report.
func TestGapCIReportOutlivesTheProfileTimeout(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", trackerTestEvents+gapCI("2s", "exec sleep 60"))
	receipts := gapRealRuns(t)

	stderr, err := gapCICommand(t, c, true)

	if err == nil {
		t.Fatal("the profile passed")
	}
	receipt := gapOnlyReceipt(t, receipts)
	if receipt.Status != "timed_out" || receipt.Tracker == nil || len(receipt.Tracker.Items) != 1 {
		t.Fatalf("status = %q, tracker = %+v, stderr:\n%s", receipt.Status, receipt.Tracker, stderr)
	}
	if item := receipt.Tracker.Items[0]; item.Outcome != "created" {
		t.Errorf("item = %+v", item)
	}
	if n := gapCountCalls(t, state, "create"); n != 1 {
		t.Errorf("%d creates", n)
	}
}

// Without include_message and log_excerpt, step errors and output stay on the host as a whole.
func TestGapCIDefaultEventSendsNoMessageAndNoLog(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "  events:\n    ci_failure: {enabled: true, profiles: [full]}\n"+trackerTestCI)
	stubRecordTracker(t, nil)
	run := gapFailedRun(c.FileDir())
	run.Steps[1].Error = "MESSAGE-MARKER " + fakeTrackerToken
	stubTrackerRun(t, run, "", nil)
	logRead := false
	readTrackerLog = func(string) ([]byte, error) {
		logRead = true
		return []byte("LOG-MARKER " + fakeTrackerToken + "\n"), nil
	}

	stderr := runCIReporter(t, c, reportSend, "full", &run, false)

	title, body := gapRequest(t, state, "create")
	if !strings.Contains(title, "unit") || !strings.Contains(body, run.ID) {
		t.Errorf("title = %q, body:\n%s", title, body)
	}
	for _, text := range []string{"MESSAGE-MARKER", "LOG-MARKER", fakeTrackerToken} {
		if strings.Contains(readFake(t, state, "stdin-create"), text) || strings.Contains(stderr, text) {
			t.Errorf("%s left the host, stderr:\n%s", text, stderr)
		}
	}
	if logRead {
		t.Error("the run log was read")
	}
}

// gapSendWithSecret reports one failed step whose run knew secret and printed log.
func gapSendWithSecret(t *testing.T, secret, log string) (title, body, runID string) {
	t.Helper()
	c, state := fakeTrackerConfig(t, "ok", trackerTestEvents+trackerTestCI)
	stubRecordTracker(t, nil)
	run := gapFailedRun(c.FileDir())
	stubTrackerRun(t, run, log, nil)
	cmd := &cobra.Command{}
	cmd.SetErr(&bytes.Buffer{})
	newCIReporter(reportSend, c, c, "", "full", []string{"SAMPLE_API_TOKEN=" + secret}).report(cmd, &run, false)
	title, body = gapRequest(t, state, "create")
	return title, body, run.ID
}

// A value encoded twice is not masked, so the check before sending has to find it.
func TestGapCIWithholdsALogWithAMissedSecret(t *testing.T) {
	const encoded = "VTFsT1ZFaEZWRWxETFhCM0xURT0="
	title, body, runID := gapSendWithSecret(t, "SYNTHETIC-pw-1", "LOG-MARKER first\nvalue "+encoded+"\nlast line\n")

	if strings.Contains(body, encoded) || strings.Contains(body, "LOG-MARKER") {
		t.Errorf("the log was sent:\n%s", body)
	}
	if strings.Count(body, tracker.Withheld) != 1 {
		t.Errorf("body:\n%s", body)
	}
	if !strings.Contains(title, "unit") || !strings.Contains(body, runID) || !strings.Contains(body, "exit status 2") {
		t.Errorf("another field is missing: title = %q, body:\n%s", title, body)
	}
}

// The last five raw lines start inside the key. The line number is as the tool printed it.
func TestGapCILogTailInsideAKeyBlock(t *testing.T) {
	var key strings.Builder
	key.WriteString("-----BEGIN PRIVATE KEY-----\n")
	for i := range 4 {
		fmt.Fprintf(&key, "SYNTHETIC/not+a/key/line%02d/%s\n", i, strings.Repeat("A", 36))
	}
	key.WriteString("-----END PRIVATE KEY-----")
	_, body, _ := gapSendWithSecret(t, key.String(), "before\n"+key.String()+"\nsample_test.go:123: broken\nlast line\n")

	if strings.Contains(body, "SYNTHETIC/") || strings.Contains(body, "AAAAAAAA") || strings.Contains(body, "PRIVATE KEY") {
		t.Errorf("a part of the key was sent:\n%s", body)
	}
	if !strings.Contains(body, "sample_test.go:123: broken") {
		t.Errorf("the line number changed:\n%s", body)
	}
}

// gapValidateDocument runs dva validate --json. Each run has its own directory, which is replaced.
func gapValidateDocument(t *testing.T, text string) (document map[string]any, failed bool) {
	t.Helper()
	stdout, _, runErr := runValidate(t, text, true)
	var named struct {
		ConfigFile string `json:"config_file"`
	}
	if err := json.Unmarshal([]byte(stdout), &named); err != nil || named.ConfigFile == "" {
		t.Fatalf("config_file = %q, err = %v\n%s", named.ConfigFile, err, stdout)
	}
	if err := json.Unmarshal([]byte(strings.ReplaceAll(stdout, filepath.Dir(named.ConfigFile), "/project")), &document); err != nil {
		t.Fatal(err)
	}
	return document, runErr != nil
}

func TestGapValidateReportOnlyAddsTheTrackerObject(t *testing.T) {
	for name, rest := range map[string]string{"valid": "", "errors": collectErrorsFixture} {
		for _, mode := range []string{"ok", "auth"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				c, _ := fakeTrackerConfig(t, mode, checkTestEvents)
				text := readFake(t, c.FileDir(), "dva.yml") + rest
				before, failedBefore := gapValidateDocument(t, text)
				setReportFlag(t, validateCmd, reportSend)
				after, failedAfter := gapValidateDocument(t, text)
				if _, ok := before["tracker"]; ok {
					t.Error("tracker is present without --report")
				}
				delete(after, "tracker")
				if failedBefore != failedAfter || !reflect.DeepEqual(before, after) {
					t.Errorf("without --report (failed %v):\n%v\nwith --report (failed %v):\n%v", failedBefore, before, failedAfter, after)
				}
			})
		}
	}
}
