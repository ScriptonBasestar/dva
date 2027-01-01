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

func TestReadWithinLeavesAStalledRead(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	defer close(release)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	_, err := readWithin(ctx, func() ([]byte, error) {
		<-release
		return nil, nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled read = %v", err)
	}
}
