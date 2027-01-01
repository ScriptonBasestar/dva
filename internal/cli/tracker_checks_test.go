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

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

func syntheticFindings() ([]validateError, []validateWarning) {
	return []validateError{{Path: "/stack/app", Message: "synthetic first"}, {Path: "/stack/db", Message: "synthetic second"}},
		[]validateWarning{{Category: "semantic", Message: "synthetic warning"}}
}

func checkReportCommand() (*cobra.Command, *bytes.Buffer) {
	var buf bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetErr(&buf)
	return cmd, &buf
}

func assertNoCalls(t *testing.T, state string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(state, "calls")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the tracker was called: %v", err)
	}
}

func TestCheckReportsThatContactNothing(t *testing.T) {
	errs, warnings := syntheticFindings()
	t.Run("event disabled", func(t *testing.T) {
		c, state := fakeTrackerConfig(t, "ok", "")
		cmd, _ := checkReportCommand()
		record := reportValidateProblems(cmd, c, reportSend, errs, warnings)
		if record == nil || record.Skipped != trackerEventDisabled || len(record.Items) != 0 {
			t.Errorf("record = %+v", record)
		}
		assertNoCalls(t, state)
	})
	t.Run("preview", func(t *testing.T) {
		c, state := fakeTrackerConfig(t, "ok", trackerTestEvents)
		cmd, stderr := checkReportCommand()
		record := reportValidateProblems(cmd, c, reportPreview, errs, warnings)
		if record == nil || len(record.Items) != 3 {
			t.Fatalf("record = %+v", record)
		}
		for _, item := range record.Items {
			if item.Outcome != trackerResultPreview {
				t.Errorf("outcome = %q", item.Outcome)
			}
		}
		if !strings.Contains(stderr.String(), "fingerprint: ") {
			t.Errorf("stderr:\n%s", stderr)
		}
		assertNoCalls(t, state)
	})
	t.Run("warnings are left out", func(t *testing.T) {
		c, _ := fakeTrackerConfig(t, "ok", "  events:\n    validate: {enabled: true}\n")
		cmd, _ := checkReportCommand()
		record := reportValidateProblems(cmd, c, reportPreview, errs, warnings)
		if record == nil || len(record.Items) != len(errs) {
			t.Errorf("record = %+v", record)
		}
	})
	t.Run("nothing to report", func(t *testing.T) {
		c, state := fakeTrackerConfig(t, "ok", trackerTestEvents)
		cmd, stderr := checkReportCommand()
		if record := reportDoctorProblems(cmd, c, reportSend, []DoctorResult{{Name: "fine", Passed: true}}); record != nil {
			t.Errorf("record = %+v", record)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr:\n%s", stderr)
		}
		assertNoCalls(t, state)
	})
	t.Run("no tracker block", func(t *testing.T) {
		cmd, stderr := checkReportCommand()
		record := reportValidateProblems(cmd, &config.Config{}, reportSend, errs, nil)
		if record == nil || len(record.Errors) != 1 || record.Errors[0].Kind != string(tracker.KindInvalid) {
			t.Fatalf("record = %+v", record)
		}
		if !strings.HasPrefix(stderr.String(), "tracker: error: ") {
			t.Errorf("stderr:\n%s", stderr)
		}
	})
}

func TestDoctorReportSendsFailedChecksOnly(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", trackerTestEvents)
	cmd, _ := checkReportCommand()
	record := reportDoctorProblems(cmd, c, reportSend, []DoctorResult{
		{Name: "passes", Passed: true},
		{Name: "repaired", Passed: true, Fixed: true},
		{Name: "broken", Finding: "synthetic finding", UserDefined: true},
	})
	if record == nil || len(record.Items) != 1 || record.Items[0].Subject != "broken" || record.Items[0].Outcome == "error" {
		t.Fatalf("record = %+v", record)
	}
	if calls := readFake(t, state, "calls"); !strings.Contains(calls, "create\n") {
		t.Errorf("calls = %q", calls)
	}
}

func TestCheckReportLimit(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "ok", trackerTestEvents+"  limits: {max_items_per_run: 1}\n")
	cmd, _ := checkReportCommand()
	errs, _ := syntheticFindings()
	record := reportValidateProblems(cmd, c, reportSend, errs, nil)
	if record == nil || len(record.Items) != 2 {
		t.Fatalf("record = %+v", record)
	}
	if record.Items[0].Outcome == trackerResultLimit || record.Items[1].Outcome != trackerResultLimit {
		t.Errorf("items = %+v", record.Items)
	}
}

func TestCheckReportFailureIsOnlyARecord(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "auth", trackerTestEvents)
	cmd, stderr := checkReportCommand()
	errs, _ := syntheticFindings()
	record := reportValidateProblems(cmd, c, reportSend, errs, nil)
	if record == nil || len(record.Errors) == 0 {
		t.Fatalf("record = %+v", record)
	}
	if data, _ := json.Marshal(record); strings.Contains(string(data)+stderr.String(), fakeTrackerToken) {
		t.Errorf("the token is shown: %s\n%s", data, stderr)
	}
}

func TestCheckReportMasksSubprojectSecrets(t *testing.T) {
	const secret = "synthetic-child-value-1"
	c, _ := fakeTrackerConfig(t, "ok", trackerTestEvents+"subprojects:\n  child: {path: child}\n")
	child := filepath.Join(c.FileDir(), "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(child, "dva.yml"), []byte("environment: {CHILD_API_TOKEN: "+secret+"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd, stderr := checkReportCommand()
	findings := []DoctorResult{{Name: "broken", Finding: "refused " + secret}}
	reportDoctorProblems(cmd, c, reportPreview, findings)
	if out := stderr.String(); strings.Contains(out, secret) || !strings.Contains(out, "refused") {
		t.Errorf("stderr:\n%s", out)
	}

	// A subproject that cannot be read may hold any value, so no message is shown.
	if err := os.Remove(filepath.Join(child, "dva.yml")); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	reportDoctorProblems(cmd, c, reportPreview, findings)
	if out := stderr.String(); strings.Contains(out, "refused") || !strings.Contains(out, tracker.Withheld) {
		t.Errorf("stderr:\n%s", out)
	}
}

// setReportFlag sets --report of a shared command for one test.
func setReportFlag(t *testing.T, cmd *cobra.Command, value string) {
	t.Helper()
	flag := cmd.Flags().Lookup("report")
	if err := cmd.Flags().Set("report", value); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = flag.Value.Set("")
		flag.Changed = false
	})
}

func TestValidateReportKeepsTheVerdictAndTheJSONDocument(t *testing.T) {
	for _, mode := range []string{"ok", "auth"} {
		t.Run(mode, func(t *testing.T) {
			c, _ := fakeTrackerConfig(t, mode, trackerTestEvents)
			body, err := os.ReadFile(c.FilePath())
			if err != nil {
				t.Fatal(err)
			}
			text := string(body) + collectErrorsFixture
			plain, _, plainErr := runValidate(t, text, true)
			setReportFlag(t, validateCmd, reportSend)
			reported, _, reportedErr := runValidate(t, text, true)
			if plainErr == nil || reportedErr == nil || plainErr.Error() != reportedErr.Error() {
				t.Fatalf("errors differ: %v / %v", plainErr, reportedErr)
			}

			var before, after map[string]json.RawMessage
			if err := json.Unmarshal([]byte(plain), &before); err != nil {
				t.Fatalf("%v\n%s", err, plain)
			}
			if err := json.Unmarshal([]byte(reported), &after); err != nil {
				t.Fatalf("stdout is not one JSON document: %v\n%s", err, reported)
			}
			if _, ok := before["tracker"]; ok {
				t.Error("tracker is present without --report")
			}
			for key := range before {
				if _, ok := after[key]; !ok {
					t.Errorf("%s is missing with --report", key)
				}
			}
			if _, ok := after["tracker"]; !ok {
				t.Errorf("no tracker key:\n%s", reported)
			}
		})
	}
}

func TestCheckReportArgs(t *testing.T) {
	cmd := &cobra.Command{}
	addReportFlag(cmd, new(string))
	if err := checkReportArgs(cmd, "", []string{"extra"}); err != nil {
		t.Errorf("without --report: %v", err)
	}
	if err := cmd.Flags().Set("report", reportSend); err != nil {
		t.Fatal(err)
	}
	// "--report preview" parses as a bare --report and an argument, and must not send.
	if err := checkReportArgs(cmd, reportSend, []string{"preview"}); err == nil {
		t.Error("an argument was accepted")
	}
	if err := checkReportArgs(cmd, "now", nil); err == nil {
		t.Error("an unknown value was accepted")
	}
	for _, c := range []*cobra.Command{validateCmd, doctorCmd} {
		if c.Flags().Lookup("report").NoOptDefVal != reportSend {
			t.Errorf("%s: a bare --report does not send", c.CommandPath())
		}
	}
}
