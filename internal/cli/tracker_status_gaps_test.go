package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
)

// gapCIStatus runs dva ci status for one receipt, whose item has the given id.
func gapCIStatus(t *testing.T, c *config.Config, id string, withTracker bool) (stdout, stderr string) {
	t.Helper()
	status, _, err := ciCmd.Find([]string{"status"})
	if err != nil {
		t.Fatal(err)
	}
	var buffer bytes.Buffer
	status.SetErr(&buffer)
	flag := status.Flags().Lookup("with-tracker")
	defer func() {
		status.SetErr(nil)
		_ = flag.Value.Set("false")
		flag.Changed = false
	}()
	if withTracker {
		if err := status.Flags().Set("with-tracker", "true"); err != nil {
			t.Fatal(err)
		}
	}
	// The command fills in the items of the reports it gets, so each call makes its own.
	stubCIReports(t, linkedRun(c.FileDir(), id))
	withEnvPolicyGlobals(t, c, true)
	stdout = captureStdout(t, func() { err = status.RunE(status, nil) })
	if err != nil {
		t.Fatalf("dva ci status failed: %v", err)
	}
	return stdout, buffer.String()
}

func gapStatusItem(t *testing.T, stdout string) cirun.TrackerItem {
	t.Helper()
	var reports []cirun.Report
	if err := json.Unmarshal([]byte(stdout), &reports); err != nil {
		t.Fatalf("%v\n%s", err, stdout)
	}
	if len(reports) != 1 || reports[0].Tracker == nil || len(reports[0].Tracker.Items) != 1 {
		t.Fatalf("stdout:\n%s", stdout)
	}
	return reports[0].Tracker.Items[0]
}

func TestGapCIStatusShowsTheItemID(t *testing.T) {
	for name, recorded := range map[string]string{
		"recorded item":                 "1",
		"item found by its fingerprint": "9",
	} {
		t.Run(name, func(t *testing.T) {
			c, state := fakeTrackerConfig(t, "ok", "")
			setFakeItem(t, state, "1", "open")

			stdout, stderr := gapCIStatus(t, c, recorded, true)

			if item := gapStatusItem(t, stdout); item.ID != "1" || item.State != "open" || item.LookupError != nil {
				t.Errorf("item = %+v, stderr:\n%s", item, stderr)
			}
		})
	}
}

// A missing token is an error only for the lookup that needs it.
func TestGapCIStatusNeedsNoTokenWithoutTheFlag(t *testing.T) {
	c, state := fakeTrackerConfig(t, "ok", "")
	setFakeItem(t, state, "1", "open")
	gapUnsetenv(t, "DVA_FAKE_TRACKER_TOKEN")

	stdout, stderr := gapCIStatus(t, c, "1", false)
	if item := gapStatusItem(t, stdout); item.LookupError != nil || item.State != "" || stderr != "" {
		t.Errorf("without the flag: item = %+v, stderr:\n%s", item, stderr)
	}

	stdout, _ = gapCIStatus(t, c, "1", true)
	if item := gapStatusItem(t, stdout); item.LookupError == nil || item.LookupError.Kind != "auth" {
		t.Errorf("with the flag: item = %+v", item)
	}
	wantNoTrackerCall(t, state)
}

func TestGapCIStatusWarnsOnceWithoutATrackerBlock(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(trackerTestCI), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	plain, _ := gapCIStatus(t, c, "1", false)
	stdout, stderr := gapCIStatus(t, c, "1", true)

	if stdout != plain {
		t.Errorf("without the flag:\n%s\nwith the flag:\n%s", plain, stdout)
	}
	if strings.Count(stderr, "warning: ") != 1 || !strings.Contains(stderr, "dva.yml has no tracker block") {
		t.Errorf("stderr:\n%s", stderr)
	}
}
