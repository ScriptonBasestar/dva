//go:build darwin || linux

package cirun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// metricsServer records the bodies it accepts and answers with status.
type metricsServer struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	bodies []string
	auth   string
}

func newMetricsServer(t *testing.T) *metricsServer {
	t.Helper()
	s := &metricsServer{status: http.StatusNoContent}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.Method != http.MethodPost || r.URL.Path != metricsImportPath {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		s.auth = r.Header.Get("Authorization")
		if s.status/100 == 2 {
			s.bodies = append(s.bodies, string(body))
		}
		if s.status/100 == 3 {
			w.Header().Set("Location", "/elsewhere")
		}
		w.WriteHeader(s.status)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *metricsServer) answer(status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status = status
}

func (s *metricsServer) received() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.bodies, "")
}

func writeMetricsConfig(t *testing.T, text string, mode os.FileMode, written time.Time) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	path := filepath.Join(root, "dva", metricsConfigName)
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Chmod(path, mode), os.Chtimes(path, written, written)); err != nil {
		t.Fatal(err)
	}
}

func metricsState(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Receipt readers ignore files whose name is not a run ID.
const (
	metricsRunFirst   = "00000000000000000000000000000001"
	metricsRunActive  = "00000000000000000000000000000002"
	metricsRunScratch = "00000000000000000000000000000003"
	metricsRunEarlier = "00000000000000000000000000000004"
)

func writeMetricsRun(t *testing.T, state, id, root, status string, finished time.Time) {
	t.Helper()
	r := Report{ID: id, Root: root, Profile: "commit", Status: status, FinishedAt: finished, Duration: 90 * time.Second}
	if err := writeReport(state, r); err != nil {
		t.Fatal(err)
	}
}

func exportMetrics(t *testing.T, opts MetricsExportOptions) MetricsExportResult {
	t.Helper()
	result, err := ExportMetrics(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestMetricsExportSendsEachFinishedRunOnce(t *testing.T) {
	server := newMetricsServer(t)
	now := time.Now()
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+server.URL+`/","token_env":"TEST_METRICS_TOKEN"}`, 0o600, now.Add(-time.Hour))
	t.Setenv("TEST_METRICS_TOKEN", "sample")
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now.Add(-time.Minute))
	writeMetricsRun(t, state, metricsRunActive, "/repo", "running", time.Time{})
	writeMetricsRun(t, state, metricsRunScratch, "/private/var/folders/a/T/check/source", "succeeded", now)
	writeMetricsRun(t, state, metricsRunEarlier, "/repo", "failed", now.Add(-48*time.Hour))

	got := exportMetrics(t, MetricsExportOptions{StateDir: state})
	if got.Runs != 1 || got.Samples != 1 || got.Skipped != 1 || got.Unreadable != 0 {
		t.Fatalf("first export = %+v", got)
	}
	if server.auth != "Bearer sample" {
		t.Error("the token named by token_env was not sent")
	}
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state}); got.Runs != 0 || got.Skipped != 0 {
		t.Fatalf("second export = %+v, want nothing", got)
	}
	writeMetricsRun(t, state, metricsRunActive, "/repo", "failed", now)
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state}); got.Runs != 1 {
		t.Fatalf("export after the active run finished = %+v", got)
	}
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state, Since: now.Add(-72 * time.Hour)}); got.Runs != 1 {
		t.Fatalf("export with an earlier since = %+v", got)
	}
	if lines := strings.Count(server.received(), "\n"); lines != 3 {
		t.Errorf("server received %d samples, want 3:\n%s", lines, server.received())
	}
}

func TestMetricsExportKeepsRunsAfterAFailure(t *testing.T) {
	server := newMetricsServer(t)
	now := time.Now()
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+server.URL+`"}`, 0o600, now.Add(-time.Hour))
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now)
	for _, status := range []int{http.StatusInternalServerError, http.StatusTemporaryRedirect} {
		server.answer(status)
		if _, err := ExportMetrics(context.Background(), MetricsExportOptions{StateDir: state}); err == nil {
			t.Fatalf("HTTP %d was accepted", status)
		}
	}
	server.answer(http.StatusOK)
	// An automatic export leaves a store that just failed alone; an explicit one does not.
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state, Automatic: true}); got.Runs != 0 {
		t.Fatalf("automatic export during the delay = %+v", got)
	}
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state}); got.Runs != 1 {
		t.Fatalf("explicit export = %+v", got)
	}
}

func TestFailedMetricsExportKeepsItsLatestCounts(t *testing.T) {
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if posts.Add(1) > 1 {
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(server.Close)
	now := time.Now()
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+server.URL+`"}`, 0o600, now.Add(-time.Hour))
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now)
	receipt, err := os.ReadFile(filepath.Join(state, metricsRunFirst+".json"))
	if err != nil {
		t.Fatal(err)
	}
	// One run more than a batch, then a damaged receipt that only the second batch reaches.
	for i := 2; i <= metricsBatchRuns+2; i++ {
		id := fmt.Sprintf("%032x", i)
		data := bytes.ReplaceAll(receipt, []byte(metricsRunFirst), []byte(id))
		if i == metricsBatchRuns+2 {
			data = []byte("{")
		}
		path := filepath.Join(state, id+".json")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		written := now.Add(time.Duration(i) * time.Second)
		if err := os.Chtimes(path, written, written); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ExportMetrics(context.Background(), MetricsExportOptions{StateDir: state})
	if err == nil || got.Runs != metricsBatchRuns || got.Unreadable != 1 {
		t.Fatalf("export failing in its second batch = %+v (%v)", got, err)
	}
}

func TestMetricsExportCancellationDoesNotDelayOthers(t *testing.T) {
	server := newMetricsServer(t)
	now := time.Now()
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+server.URL+`"}`, 0o600, now.Add(-time.Hour))
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// Called without the time limit: on a loaded host it could leave the lock held for the next export.
	_, err := runMetricsExport(ctx, MetricsExportOptions{StateDir: state, Automatic: true}, func(MetricsExportResult) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled export = %v", err)
	}
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state, Automatic: true}); got.Runs != 1 {
		t.Fatalf("automatic export after a cancellation = %+v", got)
	}
}

func TestMetricsExportKeepsItsStartingPoint(t *testing.T) {
	server := newMetricsServer(t)
	now := time.Now()
	text := `{"provider":"victoriametrics","url":"` + server.URL + `"}`
	state := metricsState(t)
	writeMetricsConfig(t, text, 0o600, now.Add(-2*time.Hour))
	exportMetrics(t, MetricsExportOptions{StateDir: state})
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now.Add(-time.Hour))
	// Neither a later edit for the same URL nor a later --since drops an undelivered run.
	writeMetricsConfig(t, text, 0o600, now)
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state, Since: now}); got.Runs != 1 {
		t.Fatalf("export after the settings were rewritten = %+v", got)
	}
}

func TestMetricsExportStartsOverForAnotherURL(t *testing.T) {
	first, second := newMetricsServer(t), newMetricsServer(t)
	now := time.Now()
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now.Add(-time.Hour))
	export := func(s *metricsServer, written, since time.Time) int {
		t.Helper()
		writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+s.URL+`"}`, 0o600, written)
		return exportMetrics(t, MetricsExportOptions{StateDir: state, Since: since}).Runs
	}
	if got := export(first, now.Add(-2*time.Hour), time.Time{}); got != 1 {
		t.Fatalf("first url received %d runs, want 1", got)
	}
	if got := export(second, now, time.Time{}); got != 0 {
		t.Errorf("second url received %d runs from before its settings", got)
	}
	// Returning keeps no record of the earlier delivery: only --since sends the run, again.
	if got := export(first, now, time.Time{}); got != 0 {
		t.Errorf("returning to the first url sent %d runs", got)
	}
	if got := export(first, now, now.Add(-2*time.Hour)); got != 1 {
		t.Errorf("returning with --since sent %d runs, want 1", got)
	}
}

func TestMetricsExportLimitsOnlyAutomaticDelivery(t *testing.T) {
	server := newMetricsServer(t)
	now := time.Now()
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+server.URL+`"}`, 0o600, now.Add(-time.Hour))
	state := metricsState(t)
	const rest = metricsBatchRuns + 1
	for i := range metricsBatchRuns + rest {
		writeMetricsRun(t, state, fmt.Sprintf("%032x", i+1), "/repo", "succeeded", now)
	}
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state, Automatic: true}); got.Runs != metricsBatchRuns {
		t.Fatalf("automatic export sent %d runs, want %d", got.Runs, metricsBatchRuns)
	}
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state}); got.Runs != rest {
		t.Fatalf("explicit export sent %d runs, want the remaining %d", got.Runs, rest)
	}
}

func TestMetricsExportDryRunWritesNothing(t *testing.T) {
	server := newMetricsServer(t)
	now := time.Now()
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+server.URL+`","token_env":"TEST_METRICS_UNSET"}`, 0o600, now.Add(-time.Hour))
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now)
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state, DryRun: true}); got.Runs != 1 || len(got.Preview) != 1 {
		t.Fatalf("dry run = %+v", got)
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 1 || server.received() != "" {
		t.Fatalf("dry run left %v (%v) and sent %q", entries, err, server.received())
	}
	// The missing token is named, and the run stays for the next export.
	if _, err := ExportMetrics(context.Background(), MetricsExportOptions{StateDir: state}); err == nil || !strings.Contains(err.Error(), "TEST_METRICS_UNSET") {
		t.Fatalf("missing token error = %v", err)
	}
}

func TestMetricsOutboxAdmitsOneExport(t *testing.T) {
	t.Parallel()
	state := metricsState(t)
	first, err := OpenMetricsOutbox(state, "https://one.example", time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OpenMetricsOutbox(state, "https://one.example", time.Now(), false); !errors.Is(err, ErrMetricsBusy) {
		t.Errorf("second export = %v, want busy", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, metricsLedgerName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenMetricsOutbox(state, "https://one.example", time.Now(), false); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Errorf("damaged ledger = %v", err)
	}
}

func TestLoadMetricsExportConfigRejectsLinks(t *testing.T) {
	const valid = `{"provider":"victoriametrics","url":"https://metrics.example"}`
	for name, link := range map[string]func(old, path string) error{
		"hard link":         os.Link,
		"absolute symlink":  os.Symlink,
		"symlink in folder": func(old, path string) error { return os.Symlink(filepath.Base(old), path) },
	} {
		writeMetricsConfig(t, valid, 0o600, time.Now())
		path, err := MetricsConfigPath()
		if err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(filepath.Dir(path), "work.json")
		if err := os.Rename(path, other); err != nil {
			t.Fatal(err)
		}
		if err := link(other, path); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadMetricsExportConfig(); err == nil || errors.Is(err, ErrMetricsNotConfigured) {
			t.Errorf("%s: error = %v, want a refusal", name, err)
		}
	}
}

func TestLoadMetricsExportConfigRejectsUnsafeSettings(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := LoadMetricsExportConfig(); !errors.Is(err, ErrMetricsNotConfigured) {
		t.Fatalf("absent settings = %v", err)
	}
	const valid = `{"provider":"victoriametrics","url":"https://metrics.example/prefix/"}`
	written := time.Now().Add(-time.Hour).Truncate(time.Second)
	writeMetricsConfig(t, valid, 0o600, written)
	cfg, err := LoadMetricsExportConfig()
	if err != nil || cfg.URL != "https://metrics.example/prefix" || !cfg.Since.Equal(written) {
		t.Fatalf("valid settings = %+v, %v", cfg, err)
	}
	writeMetricsConfig(t, valid, 0o622, written)
	if _, err := LoadMetricsExportConfig(); err == nil {
		t.Error("settings that others can write were accepted")
	}
	for name, text := range map[string]string{
		"provider":      `{"provider":"grafana","url":"https://metrics.example"}`,
		"no url":        `{"provider":"victoriametrics"}`,
		"plain http":    `{"provider":"victoriametrics","url":"http://metrics.example"}`,
		"credentials":   `{"provider":"victoriametrics","url":"https://user:hidden@metrics.example"}`,
		"query":         `{"provider":"victoriametrics","url":"https://metrics.example?key=hidden"}`,
		"fragment":      `{"provider":"victoriametrics","url":"https://metrics.example#"}`,
		"unknown":       `{"provider":"victoriametrics","url":"https://metrics.example","token":"hidden"}`,
		"repeated":      `{"provider":"victoriametrics","url":"https://a.example","url":"https://b.example"}`,
		"token name":    `{"provider":"victoriametrics","url":"https://metrics.example","token_env":"hidden-value"}`,
		"relative CA":   `{"provider":"victoriametrics","url":"https://metrics.example","ca_file":"ca.pem"}`,
		"trailing text": valid + `{}`,
	} {
		writeMetricsConfig(t, text, 0o600, written)
		if _, err := LoadMetricsExportConfig(); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Errorf("%s: error = %v, want a refusal that repeats no value", name, err)
		}
	}
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"http://metrics.example","insecure_http":true}`, 0o600, written)
	if _, err := LoadMetricsExportConfig(); err != nil {
		t.Errorf("insecure_http = %v", err)
	}
}
