package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

const previewManyItems = "  limits: {max_items_per_run: 50}\n" + trackerTestEvents

var (
	previewDigits    = regexp.MustCompile(`[0-9]+`)
	previewFieldLine = regexp.MustCompile(`^(project|source|scope|subject|status|exit code|occurred at|run|commit|dirty|dva version|dva-fingerprint): `)
)

// previewRecordedRun stores run and its log in the format of the run store and lets the preview
// read them with the real readers. Only the state directory differs from a real command.
func previewRecordedRun(t *testing.T, run cirun.Report, log string) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "state")
	for _, dir := range []string{state, filepath.Join(state, "logs")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	receipt, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{
		filepath.Join(state, run.ID+".json"):        receipt,
		filepath.Join(state, "logs", run.ID+".log"): []byte(log),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldRun, oldLog := readTrackerRun, readTrackerLog
	t.Cleanup(func() { readTrackerRun, readTrackerLog = oldRun, oldLog })
	readTrackerRun = func(ctx context.Context, id string) (cirun.Report, error) { return cirun.ReadRun(ctx, state, id) }
	readTrackerLog = func(id string) ([]byte, error) {
		return cirun.ReadLogBounded(state, id, trackerReportLogLimit)
	}
}

// previewTextHoldsItems checks that the text output shows the items of the JSON output.
func previewTextHoldsItems(t *testing.T, text string, items []trackerPreviewItem) {
	t.Helper()
	if got := strings.Count(text, "\ntitle: "); got != len(items) {
		t.Errorf("text output has %d items, JSON has %d:\n%s", got, len(items), text)
	}
	for i, item := range items {
		if want := fmt.Sprintf("\nitem %d/%d: %s\ntitle: %s\n", i+1, len(items), trackerResultPreview, item.Title); !strings.Contains(text, want) {
			t.Errorf("text output lacks %q", want)
		}
		if !strings.Contains(text, "\n"+tracker.Marker(item.Fingerprint)+"\n") {
			t.Errorf("text output lacks the marker of %q", item.Title)
		}
	}
}

func TestPreviewCIReadsARecordedRun(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI)
	const host = "build-host-7.example.test"
	recorded := failedTrackerRun(c.FileDir())
	recorded.Observability = &cirun.Observability{Host: host}
	previewRecordedRun(t, recorded, "ok\nleaked "+trackerTestSecret+" here\n")
	run := func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID[:8]) }

	report := trackerPreviewJSON(t, c, run)
	var titles []string
	for _, item := range report.Items {
		titles = append(titles, item.Title)
		if !strings.Contains(item.Body, "leaked [redacted] here") {
			t.Errorf("no masked log line in %q", item.Body)
		}
		inside := false
		for line := range strings.SplitSeq(item.Body, "\n") {
			switch {
			case line == "```":
				inside = !inside
			case !inside && line != "" && line != "message:" && line != "run log tail (all steps):" && !previewFieldLine.MatchString(line):
				t.Errorf("line is not an allowed field: %q", line)
			}
		}
	}
	if want := []string{"[dva] sample-api ci full unit: failed", "[dva] sample-api ci full slow: timed_out"}; !slices.Equal(titles, want) {
		t.Errorf("titles = %q, want %q", titles, want)
	}

	text := trackerPreviewText(t, c, run)
	previewTextHoldsItems(t, text, report.Items)
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{text, string(data)} {
		for _, reject := range []string{trackerTestSecret, host, c.FileDir()} {
			if strings.Contains(out, reject) {
				t.Errorf("output holds %q", reject)
			}
		}
	}
}

func TestPreviewValidateRendersOneItemPerProblem(t *testing.T) {
	c := trackerTestConfig(t, previewManyItems, trackerTestCI+collectErrorsFixture)
	// Problems that differ only in numbers are one item.
	problems := map[string]bool{}
	errorCount := 0
	for _, p := range trackerValidateProblems(trackerValidateErrors(c), trackerValidateWarnings(c)) {
		line, _, _ := strings.Cut(strings.TrimSpace(p.Message), "\n")
		problems[strings.Join([]string{p.Status, p.SchemaPath, p.Category, previewDigits.ReplaceAllString(line, "n")}, "\x00")] = true
		if p.Status == "error" {
			errorCount++
		}
	}
	if errorCount < 2 || len(problems) <= errorCount {
		t.Fatalf("the fixture needs several errors and a warning: %d errors, %d problems", errorCount, len(problems))
	}

	run := func() error { return previewTrackerValidate(trackerPreviewValidateCmd, c) }
	report := trackerPreviewJSON(t, c, run)
	if len(report.Items) != len(problems) {
		t.Errorf("%d items for %d problems", len(report.Items), len(problems))
	}
	missingPlan := 0
	for _, item := range report.Items {
		if !strings.HasPrefix(item.Title, "[dva] sample-api validate ") || !strings.HasSuffix(item.Title, ": "+item.Status) {
			t.Errorf("title = %q", item.Title)
		}
		if item.Status == "error" && strings.Contains(item.Body, "default_plan 'missing' is set but no plans are defined") {
			missingPlan++
		}
	}
	if missingPlan != 1 {
		t.Errorf("the missing plan has %d items, want 1", missingPlan)
	}
	previewTextHoldsItems(t, trackerPreviewText(t, c, run), report.Items)
}

func TestPreviewDoctorRendersOneItemPerFailingCheck(t *testing.T) {
	c := trackerTestConfig(t, previewManyItems, trackerTestCI+`checks:
  - {name: Sample one exists, type: file_exists, path: absent-one.txt}
  - {name: Sample two exists, type: file_exists, path: absent-two.txt}
  - {name: Sample config exists, type: file_exists, path: dva.yml}
`)
	failing := map[string]bool{}
	for _, result := range runOfflineDoctorChecks(c) {
		if !result.Passed {
			failing[result.Name+"\x00"+previewDigits.ReplaceAllString(result.Finding, "n")] = true
		}
	}

	run := func() error { return previewTrackerDoctor(trackerPreviewDoctorCmd, c) }
	report := trackerPreviewJSON(t, c, run)
	if len(report.Items) != len(failing) {
		t.Errorf("%d items for %d failing checks", len(report.Items), len(failing))
	}
	count := map[string]int{}
	for _, item := range report.Items {
		count[item.Title]++
	}
	for name, want := range map[string]int{"Sample one exists": 1, "Sample two exists": 1, "Sample config exists": 0} {
		if got := count["[dva] sample-api doctor - "+name+": failed"]; got != want {
			t.Errorf("%s has %d items, want %d", name, got, want)
		}
	}
	previewTextHoldsItems(t, trackerPreviewText(t, c, run), report.Items)
}

func TestPreviewKeepsOrdinaryValuesReadable(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI)
	// This name is a directory in the path of the config.
	name := filepath.Base(filepath.Dir(c.FileDir()))
	secrets := &trackerSecrets{names: map[string]bool{}, declared: map[string]bool{}}
	if secrets.addVar("DEBUG", "1") || secrets.addVar("APP_NAME", name) || len(secrets.values) != 0 {
		t.Errorf("ordinary values were registered as secrets: %q", secrets.values)
	}

	t.Setenv("DEBUG", "1")
	t.Setenv("APP_NAME", name)
	t.Setenv("SAMPLE_API_KEY", "abc1234")
	recorded := failedTrackerRun(c.FileDir())
	recorded.Steps[1].Error = "app " + name + " refused in try 1"
	stubTrackerRun(t, recorded, "key abc1234 refused\n", nil)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	for _, want := range []string{recorded.Steps[1].Error, "key abc1234 refused", "note: " + tracker.ShortSecretWarning} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, tracker.Withheld) {
		t.Errorf("an excerpt was withheld:\n%s", out)
	}
}
