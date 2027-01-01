//go:build darwin || linux

package cirun

import (
	"context"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"
)

func TestMetricsExportTrustsTheConfiguredCA(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	cert := filepath.Join(dir, "ca.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(cert, data, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.pem")
	if err := os.Symlink(cert, link); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now)
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+server.URL+`","ca_file":"`+link+`"}`, 0o600, now.Add(-time.Hour))
	if got := exportMetrics(t, MetricsExportOptions{StateDir: state}); got.Runs != 1 {
		t.Fatalf("export = %+v", got)
	}
}

func TestReadMetricsCARejectsUnusableFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pipe, large := filepath.Join(dir, "pipe"), filepath.Join(dir, "large")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(large, make([]byte, maxMetricsCA+1), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for path, want := range map[string]string{pipe: "regular file", dir: "regular file", large: "1 MiB"} {
		if _, err := readMetricsCA(ctx, path); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", filepath.Base(path), err, want)
		}
	}
}

// stalledFile ends its context once a file call has started, and that call never returns
// while the test runs. No wait depends on how fast the host is.
type stalledFile struct {
	context.Context
	ended, release chan struct{}
}

func newStalledFile(t *testing.T) *stalledFile {
	t.Helper()
	s := &stalledFile{Context: context.Background(), ended: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(func() { close(s.release) })
	return s
}

func (s *stalledFile) Done() <-chan struct{} { return s.ended }

func (s *stalledFile) Err() error {
	select {
	case <-s.ended:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func (s *stalledFile) wait() error {
	close(s.ended)
	<-s.release
	return errors.New("released")
}

// The bubble's clock moves only while every goroutine waits, so neither the host's load nor
// real file calls change the measured wait.
func TestMetricsExportGivesUpAfterTheGrace(t *testing.T) {
	oldLoad, oldCreate := loadMetricsConfig, createMetricsLedger
	t.Cleanup(func() { loadMetricsConfig, createMetricsLedger = oldLoad, oldCreate })
	cfg := MetricsExportConfig{URL: "https://metrics.invalid"}
	for name, stall := range map[string]func(*stalledFile){
		"settings": func(s *stalledFile) {
			loadMetricsConfig = func() (MetricsExportConfig, error) { return cfg, s.wait() }
		},
		"receipt directory": func(s *stalledFile) {
			loadMetricsConfig = func() (MetricsExportConfig, error) { return cfg, nil }
			createMetricsLedger = func(string) (*os.File, error) { return nil, s.wait() }
		},
	} {
		t.Run(name, func(t *testing.T) {
			state := metricsState(t)
			synctest.Test(t, func(t *testing.T) {
				stalled := newStalledFile(t)
				stall(stalled)
				start := time.Now()
				_, err := ExportMetrics(stalled, MetricsExportOptions{StateDir: state, Automatic: true})
				if waited := time.Since(start); waited != MetricsExportGrace || !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("gave up after %v: %v, want %v", waited, err, MetricsExportGrace)
				}
			})
		})
	}
}

func TestAbandonedMetricsExportCountsSentRuns(t *testing.T) {
	old := createMetricsLedger
	t.Cleanup(func() { createMetricsLedger = old })
	server := newMetricsServer(t)
	now := time.Now()
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+server.URL+`"}`, 0o600, now.Add(-time.Hour))
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now)
	stalled := newStalledFile(t)
	writes := 0
	createMetricsLedger = func(path string) (*os.File, error) {
		// The first write records the starting point, the second the delivered run.
		if writes++; writes == 2 {
			return nil, stalled.wait()
		}
		return old(path)
	}
	got, err := ExportMetrics(stalled, MetricsExportOptions{StateDir: state})
	if got.Runs != 1 || !errors.Is(err, context.DeadlineExceeded) || server.received() == "" {
		t.Errorf("abandoned export = %+v (%v), want the sent run counted", got, err)
	}
}

// The export must pass its own context to the CA read: it then stops in time to name the file
// and to hold back the next automatic attempt.
func TestMetricsExportLeavesAStalledCA(t *testing.T) {
	old := openMetricsCA
	t.Cleanup(func() { openMetricsCA = old })
	stalled := newStalledFile(t)
	openMetricsCA = func(string) (*os.File, error) { return nil, stalled.wait() }
	cert := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(cert, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	state := metricsState(t)
	writeMetricsRun(t, state, metricsRunFirst, "/repo", "succeeded", now)
	const url = "https://metrics.invalid"
	writeMetricsConfig(t, `{"provider":"victoriametrics","url":"`+url+`","ca_file":"`+cert+`"}`, 0o600, now.Add(-time.Hour))
	// Writing the delay can outlast the real grace on a loaded host, and the CA read's own limit
	// of 30 seconds must not pass for the caller's.
	_, err := callWithin(stalled, 20*time.Second, func() (MetricsExportResult, error) {
		return runMetricsExport(stalled, MetricsExportOptions{StateDir: state, Automatic: true}, func(MetricsExportResult) {})
	})
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "ca_file") {
		t.Fatalf("export with a stalled ca_file = %v", err)
	}
	outbox, err := OpenMetricsOutbox(state, url, now, true)
	if err != nil {
		t.Fatal(err)
	}
	if !outbox.RetryAfter().After(now) {
		t.Error("the next automatic export is not delayed")
	}
}
