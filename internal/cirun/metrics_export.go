package cirun

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

const (
	metricsImportPath   = "/api/v1/import/prometheus"
	metricsBatchRuns    = 200
	metricsPreviewLines = 20
	metricsPostTimeout  = 30 * time.Second
	metricsRetryDelay   = 5 * time.Minute

	// MetricsExportGrace is how long ExportMetrics can outlast its context. An export that
	// stopped in time uses it to record the delay before the next attempt.
	MetricsExportGrace = time.Second
)

// Test seam: no local file can stand in for one on an unreachable mount.
var loadMetricsConfig = LoadMetricsExportConfig

// MetricsExportOptions selects what one export sends.
type MetricsExportOptions struct {
	StateDir string
	// Since also exports runs that finished before the export was turned on.
	Since time.Time
	// DryRun reads and renders but contacts nothing and writes nothing.
	DryRun bool
	// Automatic sends one batch and respects the delay after a failure.
	Automatic bool
}

// MetricsExportResult reports one export. Counts cover acknowledged runs, or the selected runs
// of a dry run.
type MetricsExportResult struct {
	Destination string   `json:"destination"`
	DryRun      bool     `json:"dry_run"`
	Runs        int      `json:"runs"`
	Samples     int      `json:"samples"`
	Skipped     int      `json:"skipped"`
	Unreadable  int      `json:"unreadable"`
	Preview     []string `json:"preview,omitempty"`
}

// ExportMetrics sends the finished runs the configured destination has not received. It only
// reads receipts, so its outcome cannot change one. It returns within MetricsExportGrace of
// the end of ctx, even if the settings or the receipts are on a mount that does not answer.
// The result counts the acknowledged runs also when it gives up.
func ExportMetrics(ctx context.Context, opts MetricsExportOptions) (MetricsExportResult, error) {
	var progress atomic.Pointer[MetricsExportResult]
	progress.Store(&MetricsExportResult{})
	result, err := callWithin(ctx, MetricsExportGrace, func() (*MetricsExportResult, error) {
		r, err := runMetricsExport(ctx, opts, func(r MetricsExportResult) { progress.Store(&r) })
		return &r, err
	})
	// Only an abandoned export has no result of its own, which would be newer.
	if result == nil {
		result = progress.Load()
	}
	return *result, err
}

// runMetricsExport calls sent with the counts so far after each acknowledged batch.
func runMetricsExport(ctx context.Context, opts MetricsExportOptions, sent func(MetricsExportResult)) (result MetricsExportResult, err error) {
	cfg, err := loadMetricsConfig()
	if err != nil {
		return result, err
	}
	result = MetricsExportResult{Destination: cfg.URL, DryRun: opts.DryRun}
	outbox, err := OpenMetricsOutbox(opts.StateDir, cfg.URL, cfg.Since, opts.DryRun)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, outbox.Close()) }()
	if opts.DryRun {
		err = previewMetrics(ctx, outbox, opts.Since, &result)
		return result, err
	}
	if opts.Automatic && time.Now().Before(outbox.RetryAfter()) {
		return result, nil
	}
	// Automatic exports pause after a failure, so a broken store or setting does not hold every
	// run. An interrupted caller says nothing about either.
	failed := func(err error) error {
		if errors.Is(ctx.Err(), context.Canceled) {
			return err
		}
		return errors.Join(err, outbox.Delay(time.Now().Add(metricsRetryDelay)))
	}
	var send *metricsClient
	for {
		batch, err := outbox.Select(ctx, opts.Since, metricsBatchRuns)
		if err != nil {
			return result, failed(err)
		}
		result.Unreadable = batch.Unreadable
		done := batch.Skipped
		var samples []string
		for _, r := range batch.Runs {
			samples = append(samples, metricSamples(r)...)
			done = append(done, r.ID)
		}
		if len(samples) > 0 {
			if send == nil {
				if send, err = newMetricsClient(ctx, cfg); err != nil {
					return result, failed(err)
				}
			}
			if err := send.post(ctx, samples); err != nil {
				return result, failed(err)
			}
		}
		// Counted before the ledger write, which can fail or stall after the store has the runs.
		result.Runs += len(batch.Runs)
		result.Samples += len(samples)
		result.Skipped += len(batch.Skipped)
		sent(result)
		if len(done) > 0 {
			if err := outbox.MarkSent(done); err != nil {
				return result, err
			}
		}
		if !batch.More || opts.Automatic {
			return result, nil
		}
	}
}

func previewMetrics(ctx context.Context, outbox *MetricsOutbox, since time.Time, result *MetricsExportResult) error {
	batch, err := outbox.Select(ctx, since, math.MaxInt)
	if err != nil {
		return err
	}
	result.Runs, result.Skipped, result.Unreadable = len(batch.Runs), len(batch.Skipped), batch.Unreadable
	for _, r := range batch.Runs {
		samples := metricSamples(r)
		result.Samples += len(samples)
		room := metricsPreviewLines - len(result.Preview)
		result.Preview = append(result.Preview, samples[:min(room, len(samples))]...)
	}
	return nil
}

type metricsClient struct {
	http  *http.Client
	url   string
	token string
}

func newMetricsClient(ctx context.Context, cfg MetricsExportConfig) (*metricsClient, error) {
	c := &metricsClient{url: cfg.URL + metricsImportPath}
	if cfg.TokenEnv != "" {
		c.token = os.Getenv(cfg.TokenEnv)
		if c.token == "" {
			return nil, fmt.Errorf("environment variable %s, named by token_env, is not set", cfg.TokenEnv)
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if cfg.CAFile != "" {
		// An explicit export has no deadline of its own.
		ctx, cancel := context.WithTimeout(ctx, metricsPostTimeout)
		defer cancel()
		pem, err := readMetricsCA(ctx, cfg.CAFile)
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("ca_file %s holds no PEM certificate", cfg.CAFile)
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	c.http = &http.Client{
		Transport: transport, Timeout: metricsPostTimeout,
		// Following a redirect could hand the token and the metrics to another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

func (c *metricsClient) post(ctx context.Context, samples []string) error {
	body := strings.NewReader(strings.Join(samples, "\n") + "\n")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.url, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if wrapped, ok := errors.AsType[*url.Error](err); ok {
			err = wrapped.Err
		}
		return fmt.Errorf("send metrics to %s: %w", req.URL.Host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	// The body is not reported, since a server can echo the request in it.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("send metrics to %s: HTTP status %d", req.URL.Host, resp.StatusCode)
	}
	return nil
}
