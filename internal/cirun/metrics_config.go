package cirun

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	metricsConfigName = "ci-metrics-export.json"
	// MetricsProviderVictoriaMetrics is the one supported destination. Grafana stores no
	// metrics itself; it reads them from a store such as this one.
	MetricsProviderVictoriaMetrics = "victoriametrics"
)

// ErrMetricsNotConfigured means this host has no export settings, which turns the export off.
var ErrMetricsNotConfigured = errors.New("CI metrics export is not configured")

var metricsTokenEnv = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// MetricsExportConfig belongs to the host, never to a project: a dva.yml that could name a
// destination and a token variable would let any checkout send a secret to its own server.
type MetricsExportConfig struct {
	Provider     string
	URL          string
	TokenEnv     string
	CAFile       string
	InsecureHTTP bool
	// Since is when the settings were last written. Earlier runs need an explicit request.
	Since time.Time
}

// MetricsConfigPath is where the host settings are read from.
func MetricsConfigPath() (string, error) {
	root := os.Getenv("XDG_CONFIG_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(home, ".config")
	}
	return filepath.Join(root, "dva", metricsConfigName), nil
}

// LoadMetricsExportConfig returns ErrMetricsNotConfigured when the settings file is absent.
func LoadMetricsExportConfig() (MetricsExportConfig, error) {
	var cfg MetricsExportConfig
	path, err := MetricsConfigPath()
	if err != nil {
		return cfg, err
	}
	fail := func(err error) (MetricsExportConfig, error) {
		return MetricsExportConfig{}, fmt.Errorf("%s: %w", path, err)
	}
	named, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, ErrMetricsNotConfigured
	}
	if err != nil {
		return fail(err)
	}
	if !named.Mode().IsRegular() {
		return fail(errors.New("must be a regular file, not a link"))
	}
	base, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return fail(err)
	}
	defer func() { _ = base.Close() }()
	f, err := openJUnit(base, metricsConfigName)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fail(err)
	}
	// os.Root follows a link that stays inside the directory, whatever the open flags say.
	if !os.SameFile(named, info) {
		return fail(errors.New("changed while it was being read"))
	}
	if info.Size() > 65536 || info.Mode().Perm()&0o022 != 0 {
		return fail(errors.New("must be at most 64 KiB and writable by its owner only"))
	}
	if err := decodeMetricsConfig(io.LimitReader(f, 65537), &cfg); err != nil {
		return fail(err)
	}
	if err := cfg.validate(); err != nil {
		return fail(err)
	}
	cfg.Since = info.ModTime()
	return cfg, nil
}

func decodeMetricsConfig(r io.Reader, cfg *MetricsExportConfig) error {
	dec := json.NewDecoder(r)
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return errors.New("expected a JSON object")
	}
	fields := map[string]any{
		"provider": &cfg.Provider, "url": &cfg.URL, "token_env": &cfg.TokenEnv,
		"ca_file": &cfg.CAFile, "insecure_http": &cfg.InsecureHTTP,
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return errors.New("invalid JSON")
		}
		name, ok := key.(string)
		dst := fields[name]
		if !ok || dst == nil {
			return fmt.Errorf("unknown or repeated setting %q", name)
		}
		// The decoder's message can quote the value, which may be a misplaced secret.
		if err := dec.Decode(dst); err != nil {
			return fmt.Errorf("invalid value for %s", name)
		}
		delete(fields, name)
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return errors.New("invalid JSON")
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected content after the JSON object")
	}
	return nil
}

func (c *MetricsExportConfig) validate() error {
	if c.Provider != MetricsProviderVictoriaMetrics {
		return fmt.Errorf("provider must be %q", MetricsProviderVictoriaMetrics)
	}
	u, err := url.Parse(c.URL)
	if err != nil || u.Hostname() == "" {
		return errors.New("url must be an absolute https URL")
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(c.URL, "#") {
		return errors.New("url must not contain credentials, a query or a fragment; name the token variable in token_env")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !c.InsecureHTTP && !metricsLoopback(u.Hostname()) {
			return errors.New("url must use https; insecure_http: true accepts unencrypted http")
		}
	default:
		return errors.New("url must use https")
	}
	c.URL = strings.TrimRight(c.URL, "/")
	if c.TokenEnv != "" && !metricsTokenEnv.MatchString(c.TokenEnv) {
		return errors.New("token_env must be the name of an environment variable")
	}
	if c.CAFile != "" && !filepath.IsAbs(c.CAFile) {
		return errors.New("ca_file must be an absolute path")
	}
	return nil
}

func metricsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
