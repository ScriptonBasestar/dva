package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestQueueDrainExportsAfterItsVerdict(t *testing.T) {
	oldDrain, oldExport, oldJSON, oldDry := queueDrain, exportAfterRun, jsonOutput, dryRun
	t.Cleanup(func() { queueDrain, exportAfterRun, jsonOutput, dryRun = oldDrain, oldExport, oldJSON, oldDry })
	jsonOutput = false
	for _, tc := range []struct {
		name   string
		ran    int
		dryRun bool
		want   int
	}{{"ran", 1, false, 1}, {"idle", 0, false, 0}, {"dry run", 1, true, 0}} {
		dryRun = tc.dryRun
		queueDrain = func(context.Context, cirun.DrainOptions) cirun.DrainDocument {
			doc := cirun.DrainDocument{State: cirun.DrainIdle}
			doc.Processed.Ran = tc.ran
			return doc
		}
		var out bytes.Buffer
		calls := 0
		exportAfterRun = func(*cobra.Command) {
			calls++
			if out.Len() == 0 {
				t.Errorf("%s: the export came before the verdict", tc.name)
			}
		}
		cmd := &cobra.Command{}
		cmd.SetOut(&out)
		cmd.SetErr(&bytes.Buffer{})
		cmd.SetContext(context.Background())
		if err := runQueueDrain(cmd); err != nil || calls != tc.want {
			t.Errorf("%s: %d exports (%v), want %d", tc.name, calls, err, tc.want)
		}
	}
}

func TestAutomaticExportStaysWithinItsBudget(t *testing.T) {
	old := exportMetrics
	t.Cleanup(func() { exportMetrics = old })
	t.Setenv(config.CIParentRunEnv, "")
	calls := 0
	exportMetrics = func(ctx context.Context, opts cirun.MetricsExportOptions) (cirun.MetricsExportResult, error) {
		calls++
		end, ok := ctx.Deadline()
		if !ok || time.Until(end) > metricsExportBudget-cirun.MetricsExportGrace || !opts.Automatic {
			t.Errorf("deadline %v (set %t), options %+v", end, ok, opts)
		}
		return cirun.MetricsExportResult{}, nil
	}
	exportFinishedRuns(&cobra.Command{})
	if calls != 1 {
		t.Errorf("%d exports, want 1", calls)
	}
}

func TestMetricsWarningIsOneLine(t *testing.T) {
	t.Parallel()
	got := metricsWarning(errors.Join(errors.New("first"), errors.New("second")))
	if strings.Count(got, "\n") != 1 || !strings.HasSuffix(got, "first; second\n") {
		t.Errorf("warning = %q", got)
	}
}

func TestExportFinishedRunsReportsOnlyProblems(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv(config.CIParentRunEnv, "")
	export := func() string {
		var stderr bytes.Buffer
		cmd := &cobra.Command{}
		cmd.SetErr(&stderr)
		exportFinishedRuns(cmd)
		return stderr.String()
	}
	if got := export(); got != "" {
		t.Errorf("without settings: %q", got)
	}
	if err := os.Mkdir(filepath.Join(root, "dva"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dva", "ci-metrics-export.json"), []byte(`{"provider":"other"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := export(); !strings.HasPrefix(got, "warning: CI metrics were not sent") || strings.Count(got, "\n") != 1 {
		t.Errorf("invalid settings: %q", got)
	}
	t.Setenv(config.CIParentRunEnv, "parent")
	if got := export(); got != "" {
		t.Errorf("nested run: %q", got)
	}
}
