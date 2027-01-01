package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
)

// stubRecordTracker keeps tests away from the receipts of this host.
func stubRecordTracker(t *testing.T, err error) *[]cirun.TrackerRecord {
	t.Helper()
	old := recordTracker
	t.Cleanup(func() { recordTracker = old })
	var records []cirun.TrackerRecord
	recordTracker = func(_ string, record cirun.TrackerRecord) error {
		records = append(records, record)
		return err
	}
	return &records
}

func runCIReporter(t *testing.T, c *config.Config, mode, profile string, run *cirun.Report, interrupted bool) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)
	newCIReporter(mode, c, c, "", profile, nil).report(cmd, run, interrupted)
	return stderr.String()
}

func TestCIReportSendsEachFailedStep(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", trackerTestEvents+trackerTestCI)
	records := stubRecordTracker(t, nil)
	run := failedTrackerRun(c.FileDir())
	stubTrackerRun(t, run, "synthetic log line\n", nil)

	stderr := runCIReporter(t, c, reportSend, "full", &run, false)

	if run.Status != "failed" || run.Tracker == nil || len(run.Tracker.Items) != 2 || len(run.Tracker.Errors) != 0 {
		t.Fatalf("status = %q, tracker = %+v, stderr:\n%s", run.Status, run.Tracker, stderr)
	}
	if first := run.Tracker.Items[0]; first.Outcome != "created" || first.ID == "" || first.URL == "" {
		t.Errorf("first item = %+v", first)
	}
	if len(*records) != 1 || len((*records)[0].Items) != 2 {
		t.Errorf("recorded = %+v", *records)
	}
	if !strings.Contains(stderr, "tracker: created ") {
		t.Errorf("stderr:\n%s", stderr)
	}
	calls := readFake(t, state, "calls")
	if !strings.HasPrefix(calls, "check\n") || !strings.Contains(calls, "create\n") {
		t.Errorf("calls:\n%s", calls)
	}
}

func TestCIReportContactsNothing(t *testing.T) {
	cases := map[string]struct {
		mode, profile string
		interrupted   bool
		change        func(*cirun.Report)
		want          string
	}{
		"preview":       {mode: reportPreview, profile: "full", want: "fingerprint: "},
		"unlisted":      {mode: reportSend, profile: "commit", want: "tracker: profile not listed in tracker events"},
		"interrupted":   {mode: reportSend, profile: "full", interrupted: true, want: "tracker: interrupted"},
		"shared":        {mode: reportSend, profile: "full", change: func(r *cirun.Report) { r.SharedRun = "other" }, want: "received from another run"},
		"joined":        {mode: reportSend, profile: "full", change: func(r *cirun.Report) { r.Queue = &cirun.QueueObservation{Role: "joined"} }, want: "received from another run"},
		"succeeded":     {mode: reportSend, profile: "full", change: func(r *cirun.Report) { r.Status, r.Steps = "succeeded", nil }},
		"busy":          {mode: reportSend, profile: "full", change: func(r *cirun.Report) { r.Status = "busy" }},
		"canceled run":  {mode: reportSend, profile: "full", change: func(r *cirun.Report) { r.Status = "canceled" }},
		"no failed one": {mode: reportSend, profile: "full", change: func(r *cirun.Report) { r.Steps = nil }, want: "without a failed step"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			c, state := fakeTrackerConfig(t, "ok", trackerTestEvents+trackerTestCI)
			records := stubRecordTracker(t, nil)
			run := failedTrackerRun(c.FileDir())
			if test.change != nil {
				test.change(&run)
			}
			stubTrackerRun(t, run, "", nil)

			stderr := runCIReporter(t, c, test.mode, test.profile, &run, test.interrupted)

			if _, err := os.Stat(filepath.Join(state, "calls")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the tracker was contacted: %v", err)
			}
			if !strings.Contains(stderr, test.want) || test.want == "" && stderr != "" {
				t.Errorf("stderr = %q, want %q", stderr, test.want)
			}
			// The receipt keeps what was sent. A preview has items in the output only.
			if len(*records) != 0 {
				t.Errorf("recorded = %+v", *records)
			}
			if test.mode == reportPreview && (run.Tracker == nil || len(run.Tracker.Items) != 2 ||
				run.Tracker.Items[0].Outcome != trackerResultPreview) {
				t.Errorf("tracker = %+v", run.Tracker)
			}
		})
	}
}

func TestCIReportDisabledEventContactsNothing(t *testing.T) {
	events := strings.Replace(trackerTestEvents, "enabled: true\n      profiles", "enabled: false\n      profiles", 1)
	c, state := fakeTrackerConfig(t, "ok", events+trackerTestCI)
	records := stubRecordTracker(t, nil)
	run := failedTrackerRun(c.FileDir())

	stderr := runCIReporter(t, c, reportSend, "full", &run, false)

	if _, err := os.Stat(filepath.Join(state, "calls")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the tracker was contacted: %v", err)
	}
	if !strings.Contains(stderr, "tracker: event disabled in dva.yml") || len(*records) != 0 {
		t.Errorf("stderr = %q, recorded = %+v", stderr, *records)
	}
}

func TestCIReportFailuresAreOnlyWarnings(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "auth", trackerTestEvents+trackerTestCI)
	stubRecordTracker(t, errors.New("disk full"))
	run := failedTrackerRun(c.FileDir())
	stubTrackerRun(t, run, "", nil)

	stderr := runCIReporter(t, c, reportSend, "full", &run, false)

	if run.Status != "failed" || run.Tracker == nil || len(run.Tracker.Errors) == 0 || run.Tracker.Errors[0].Kind != "auth" {
		t.Fatalf("status = %q, tracker = %+v", run.Status, run.Tracker)
	}
	if !strings.Contains(stderr, "tracker: error: auth: ") ||
		!strings.Contains(stderr, "tracker: warning: the outcome was not recorded in the receipt") {
		t.Errorf("stderr:\n%s", stderr)
	}
	if strings.Contains(stderr, fakeTrackerToken) {
		t.Error("stderr holds the token")
	}
}

func TestCIReportRedactsValuesGivenToSteps(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "ok", trackerTestEvents+trackerTestCI)
	stubRecordTracker(t, nil)
	run := failedTrackerRun(c.FileDir())
	const value = "synthetic-step-value-7"
	run.Steps[1].Error = "refused " + value
	stubTrackerRun(t, run, "step printed "+value+"\n", nil)
	var stderr bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&stderr)

	newCIReporter(reportPreview, c, c, "", "full", []string{"SAMPLE_API_TOKEN=" + value}).report(cmd, &run, false)

	if !strings.Contains(stderr.String(), "fingerprint: ") || strings.Contains(stderr.String(), value) {
		t.Errorf("stderr:\n%s", stderr.String())
	}
}

// The route is the one of dva ci: the report changes neither the error nor the status.
func TestCIReportKeepsTheVerdictOfTheCommand(t *testing.T) {
	t.Setenv(config.CIParentRunEnv, "")
	t.Setenv(ciSupervisorEnv, "")
	if err := os.Unsetenv(ciSupervisorEnv); err != nil {
		t.Fatal(err)
	}
	oldContext := ciCmd.Context()
	if oldContext == nil {
		oldContext = context.Background()
	}
	ciCmd.SetContext(context.Background())
	var stderr bytes.Buffer
	ciCmd.SetErr(&stderr)
	flag := ciCmd.Flags().Lookup("report")
	t.Cleanup(func() {
		ciCmd.SetContext(oldContext)
		ciCmd.SetErr(nil)
		ciReport, flag.Changed = "", false
	})
	c, _ := fakeTrackerConfig(t, "auth", trackerTestEvents+trackerTestCI)
	stubRecordTracker(t, nil)
	run := failedTrackerRun(c.FileDir())
	stubTrackerRun(t, run, "", nil)
	verdict := errors.New("synthetic verdict")
	oldRun := runCI
	t.Cleanup(func() { runCI = oldRun })
	runCI = func(context.Context, cirun.Options) (cirun.Report, error) { return run, verdict }
	withEnvPolicyGlobals(t, c, false)
	if err := ciCmd.Flags().Set("report", reportSend); err != nil {
		t.Fatal(err)
	}

	var runErr error
	stdout := captureStdout(t, func() { runErr = ciCmd.RunE(ciCmd, []string{"full"}) })

	if !errors.Is(runErr, verdict) {
		t.Errorf("error = %v, want the verdict", runErr)
	}
	if !strings.Contains(stderr.String(), "tracker: error: auth: ") {
		t.Errorf("stdout:\n%s\nstderr:\n%s", stdout, stderr.String())
	}
}

func TestCIReportFlagRefusals(t *testing.T) {
	cases := [][]string{
		{"--report=now"},
		{"--report", "--list"},
		{"--report", "--plan"},
		{"--report", "--lookup"},
		{"--report", "--static-only"},
		{"--report", "--dry-run"},
	}
	for _, args := range cases {
		cmd := &cobra.Command{}
		addReportFlag(cmd, &ciReport)
		for _, name := range []string{"list", "plan", "lookup", "static-only", "dry-run"} {
			cmd.Flags().Bool(name, false, "")
		}
		t.Cleanup(func() { ciReport = "" })
		if err := cmd.Flags().Parse(args); err != nil {
			t.Fatal(err)
		}
		if err := checkCIReportFlags(cmd); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
}
