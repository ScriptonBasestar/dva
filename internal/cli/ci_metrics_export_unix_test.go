//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

const metricsExitHelperEnv = "DVA_METRICS_EXIT_HELPER"

// metricsExitHelper runs the real entry point and the real export. Only the run, the drain and
// the receipt directory, named by the helper variable, are stand-ins.
func metricsExitHelper(state string) {
	runCI = func(_ context.Context, opts cirun.Options) (cirun.Report, error) {
		if opts.ProfileName == "dev" {
			return cirun.Report{ID: "fixture", Status: "failed"}, errors.New("step check failed")
		}
		return cirun.Report{ID: "fixture", Status: "succeeded"}, nil
	}
	queueDrain = func(_ context.Context, opts cirun.DrainOptions) cirun.DrainDocument {
		doc := cirun.DrainDocument{State: cirun.DrainIdle}
		if opts.SchedulePath != "" {
			doc.State = cirun.DrainWorktreeRetained
		}
		doc.ExitCode = cirun.DrainStateExit(doc.State)
		doc.Processed.Ran = 1
		return doc
	}
	exportMetrics = func(ctx context.Context, opts cirun.MetricsExportOptions) (cirun.MetricsExportResult, error) {
		opts.StateDir = state
		return cirun.ExportMetrics(ctx, opts)
	}
	exportAfterRun = exportFinishedRuns
	os.Args = append([]string{"dva"}, os.Args[3:]...)
	Execute()
	os.Exit(0)
}

// The exit code is set after the command returns, so only a child process shows it.
func TestFailedMetricsDeliveryKeepsTheExitCode(t *testing.T) {
	if state := os.Getenv(metricsExitHelperEnv); state != "" {
		metricsExitHelper(state)
	}
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	for _, tc := range []struct {
		name     string
		args     []string
		verdict  string
		exitCode int
	}{
		{"succeeded run", []string{"commit"}, "CI fixture: succeeded", 0},
		{"failed run", []string{"dev"}, "CI fixture: failed", 1},
		{"idle drain", []string{"queue", "drain"}, "drain idle", 0},
		{"blocked drain", []string{"queue", "drain", "--schedule", "/schedule"}, "drain worktree_retained", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, state := t.TempDir(), t.TempDir()
			write := func(path, text string) {
				t.Helper()
				if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			steps := ":\n      steps:\n        - name: check\n          run: \"true\"\n"
			write(filepath.Join(dir, "dva.yml"), "ci:\n  profiles:\n    commit"+steps+"    dev"+steps)
			if err := os.Chmod(state, 0o700); err != nil {
				t.Fatal(err)
			}
			// Later than the settings, so the run counts as finished after the export was turned on.
			finished := time.Now().Add(time.Hour)
			id := strings.Repeat("a", 32)
			receipt, err := json.Marshal(cirun.Report{
				ID: id, Root: "/repo", Profile: "commit", Status: "succeeded",
				FinishedAt: finished, Duration: time.Second,
			})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(state, id+".json")
			write(path, string(receipt))
			if err := os.Chtimes(path, finished, finished); err != nil {
				t.Fatal(err)
			}
			run := func() string {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				args := append([]string{"-test.run=^TestFailedMetricsDeliveryKeepsTheExitCode$", "--", "ci"}, tc.args...)
				cmd := exec.CommandContext(ctx, os.Args[0], args...)
				cmd.Dir = dir
				cmd.Env = []string{
					"PATH=" + os.Getenv("PATH"),
					"HOME=" + dir,
					"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
					"DVA_FILE=" + filepath.Join(dir, "dva.yml"),
					"GOCOVERDIR=" + t.TempDir(),
					metricsExitHelperEnv + "=" + state,
				}
				out, err := cmd.CombinedOutput()
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exitCode {
					t.Fatalf("command ended with %v, want exit code %d; output %q", err, tc.exitCode, out)
				}
				return string(out)
			}

			before := requests.Load()
			plain := run()
			if requests.Load() != before {
				t.Fatal("a run without settings contacted the store")
			}
			write(filepath.Join(dir, "config", "dva", "ci-metrics-export.json"), `{"provider":"victoriametrics","url":"`+server.URL+`"}`)
			got := run()
			if n := requests.Load() - before; n != 1 {
				t.Fatalf("the store received %d requests, want 1; output %q", n, got)
			}
			// Apart from one line after the verdict, a failed delivery leaves the output alone.
			start := strings.Index(got, "warning: CI metrics were not sent")
			if start < 0 || !strings.Contains(got[:start], tc.verdict) {
				t.Fatalf("output %q has no warning after the verdict", got)
			}
			line, rest, _ := strings.Cut(got[start:], "\n")
			if !strings.Contains(line, "HTTP status 500") || got[:start]+rest != plain {
				t.Errorf("output with a failed delivery:\n%s\nwithout settings:\n%s", got, plain)
			}
			if after, err := os.ReadFile(path); err != nil || !bytes.Equal(after, receipt) {
				t.Errorf("receipt after a failed delivery = %q (%v), want %q", after, err, receipt)
			}
		})
	}
}
