package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// checkTestEvents enables the two check events. trackerTestEvents also names a CI profile, which
// makes the tracker block invalid in a config without a ci section.
const checkTestEvents = `  events:
    validate: {enabled: true, include_warnings: true, include_message: true}
    doctor: {enabled: true, include_message: true}
`

func syntheticFindings() ([]validateError, []validateWarning) {
	return []validateError{{Path: "stack.app", Message: "synthetic first"}, {Path: "stack.db", Message: "synthetic second"}},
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
		c, state := fakeTrackerConfig(t, "ok", checkTestEvents)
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
		c, state := fakeTrackerConfig(t, "ok", checkTestEvents)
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
	c, state := fakeTrackerConfig(t, "ok", checkTestEvents)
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
	c, _ := fakeTrackerConfig(t, "ok", checkTestEvents+"  limits: {max_items_per_run: 1}\n")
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
	c, _ := fakeTrackerConfig(t, "auth", checkTestEvents)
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
	c, _ := fakeTrackerConfig(t, "ok", checkTestEvents+"subprojects:\n  child: {path: child}\n")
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
			c, _ := fakeTrackerConfig(t, mode, checkTestEvents)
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

// stubDockerDown puts a docker that always fails first on PATH, so the Docker check of doctor is
// a failing built-in one and no daemon is asked.
func stubDockerDown(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/bin"+string(os.PathListSeparator)+"/usr/bin")
}

func runDoctorJSON(t *testing.T, c *config.Config, strict bool) (map[string]json.RawMessage, error) {
	t.Helper()
	old := doctorStrict
	t.Cleanup(func() { doctorStrict = old })
	doctorStrict = strict
	withEnvPolicyGlobals(t, c, true)
	var err error
	out := captureStdout(t, func() { err = doctorCmd.RunE(doctorCmd, nil) })
	var document map[string]json.RawMessage
	if jsonErr := json.Unmarshal([]byte(out), &document); jsonErr != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", jsonErr, out)
	}
	return document, err
}

func TestDoctorReportKeepsTheExitCodeAndTheJSONDocument(t *testing.T) {
	const userCheck = "checks:\n  - {name: Sample file exists, type: file_exists, path: absent.txt}\n"
	for name, tt := range map[string]struct {
		checks             string
		fails, strictFails bool
	}{
		"advisory": {checks: "", strictFails: true},
		"user":     {checks: userCheck, fails: true, strictFails: true},
	} {
		for _, mode := range []string{"ok", "auth"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				stubDockerDown(t)
				c, _ := fakeTrackerConfig(t, mode, checkTestEvents+tt.checks)
				for _, strict := range []bool{false, true} {
					want := tt.fails
					if strict {
						want = tt.strictFails
					}
					before, plain := runDoctorJSON(t, c, strict)
					if (plain != nil) != want {
						t.Fatalf("strict=%v: error = %v", strict, plain)
					}
					t.Run(fmt.Sprintf("strict=%v", strict), func(t *testing.T) {
						setReportFlag(t, doctorCmd, reportSend)
						after, reported := runDoctorJSON(t, c, strict)
						if fmt.Sprint(plain) != fmt.Sprint(reported) {
							t.Errorf("errors differ: %v / %v", plain, reported)
						}
						if string(before["checks"]) != string(after["checks"]) {
							t.Errorf("checks changed:\n%s\n%s", before["checks"], after["checks"])
						}
						if _, ok := before["tracker"]; ok {
							t.Error("tracker is present without --report")
						}
						if _, ok := after["tracker"]; !ok {
							t.Error("no tracker key")
						}
					})
				}
			})
		}
	}
}

func TestCheckReportWithoutIncludeMessageSendsNoMessage(t *testing.T) {
	events := "  events:\n    validate: {enabled: true}\n    doctor: {enabled: true}\n"
	message := "refused " + fakeTrackerToken
	for name, report := range map[string]func(*cobra.Command, *config.Config) *cirun.TrackerRecord{
		"validate": func(cmd *cobra.Command, c *config.Config) *cirun.TrackerRecord {
			return reportValidateProblems(cmd, c, reportSend, []validateError{{Message: message}}, nil)
		},
		"doctor": func(cmd *cobra.Command, c *config.Config) *cirun.TrackerRecord {
			return reportDoctorProblems(cmd, c, reportSend, []DoctorResult{{Name: "broken", Finding: message}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, state := fakeTrackerConfig(t, "ok", events)
			cmd, stderr := checkReportCommand()
			if record := report(cmd, c); record == nil || len(record.Items) != 1 {
				t.Fatalf("record = %+v", record)
			}
			for _, sent := range []string{readFake(t, state, "stdin-create"), stderr.String()} {
				if strings.Contains(sent, "refused") || strings.Contains(sent, fakeTrackerToken) {
					t.Errorf("the message left:\n%s", sent)
				}
			}
		})
	}
}

func TestValidateReportLeavesOutSuppressedWarnings(t *testing.T) {
	c, _ := fakeTrackerConfig(t, "ok", checkTestEvents)
	body, err := os.ReadFile(c.FilePath())
	if err != nil {
		t.Fatal(err)
	}
	// One compose file no stack entry lists: exactly one drift warning to suppress or not.
	files := map[string]string{"compose.ci.yaml": composeStub}
	validate := func(t *testing.T, text string) validateReport {
		loaded := loadSuppressionConfig(t, suppressionFixture(t, text, files))
		withEnvPolicyGlobals(t, loaded, true)
		var runErr error
		out := captureStdout(t, func() { runErr = validateCmd.RunE(validateCmd, nil) })
		var document validateReport
		if err := json.Unmarshal([]byte(out), &document); err != nil || runErr != nil {
			t.Fatalf("%v / %v\n%s", runErr, err, out)
		}
		return document
	}
	setReportFlag(t, validateCmd, reportPreview)
	shown := validate(t, string(body))
	if shown.Tracker == nil || len(shown.Tracker.Items) != 1 || shown.Tracker.Items[0].Subject != "config_drift" {
		t.Fatalf("the warning is not reported: %+v", shown)
	}
	hidden := validate(t, string(body)+"drift_ignore:\n  - \"compose.ci.yaml\"\n")
	if hidden.Tracker != nil || len(hidden.Suppressed) != 1 {
		t.Errorf("a suppressed warning is reported: %+v", hidden)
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
