// Package resourceadmission defines the host's cooperative resource budget.
package resourceadmission

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"
)

// Policy is an explicit host configuration; it is not inferred from CPU count.
type Policy struct {
	Capacity      int            `json:"capacity"`
	MaxRunning    int            `json:"max_running"`
	MaxHeavy      int            `json:"max_heavy"`
	Weights       map[string]int `json:"weights"`
	WorkerLimits  map[string]int `json:"worker_limits,omitempty"`
	AgingInterval string         `json:"aging_interval"`
}

// ReadHostFile reads a host configuration file the way every host policy is
// read: an absolute path, opened without following a symlink, naming a
// current-user-owned regular file of at most 64KiB. what names the file in
// errors.
func ReadHostFile(path, what string) (data []byte, retErr error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("%s path must be absolute", what)
	}
	f, err := openPolicy(path)
	if err != nil {
		return nil, err
	}
	defer func() { retErr = errors.Join(retErr, f.Close()) }()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !opened.Mode().IsRegular() || !owned(opened) || opened.Size() > 65536 {
		return nil, fmt.Errorf("%s must be a current-user-owned regular file of at most 64KiB", what)
	}
	data, err = io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return nil, err
	}
	if len(data) > 65536 {
		return nil, fmt.Errorf("%s exceeds size limit", what)
	}
	return data, nil
}

// ReadPolicy rejects relative paths, symlinks, non-regular files and malformed
// input. The returned digest is a hash of normalized validated policy values.
func ReadPolicy(path string) (p Policy, digest string, retErr error) {
	data, err := ReadHostFile(path, "resource policy")
	if err != nil {
		return p, "", err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err = d.Decode(&p); err != nil {
		return p, "", fmt.Errorf("invalid resource policy: %w", err)
	}
	var extra any
	if err = d.Decode(&extra); err != io.EOF {
		return p, "", errors.New("resource policy must contain one JSON value")
	}
	if p.Capacity < 1 || p.MaxRunning < 1 || p.MaxHeavy < 0 || p.MaxHeavy > p.MaxRunning || len(p.Weights) != 2 || p.Weights["light"] < 1 || p.Weights["heavy"] < p.Weights["light"] || p.Weights["light"] > p.Capacity || p.Weights["heavy"] > p.Capacity {
		return p, "", errors.New("invalid resource capacity, limits or weights")
	}
	for class, limit := range p.WorkerLimits {
		if (class != "light" && class != "heavy" && class != "background_heavy") || limit < 1 {
			return p, "", errors.New("invalid worker_limits")
		}
	}
	if duration, err := time.ParseDuration(p.AgingInterval); err != nil || duration <= 0 {
		return p, "", errors.New("aging_interval must be a positive duration")
	}
	digest, err = p.fingerprint()
	return p, digest, err
}

// WorkerLimit combines the class and optional background cap with the
// queue allocation. A zero allocation means a direct, unpooled run.
func (p Policy) WorkerLimit(class, priority string, cores int) int {
	limit := p.WorkerLimits[class]
	if cores > 0 {
		limit = QueueWorkerLimit(p, class, cores)
	}
	if class == "heavy" && priority == "background" {
		if cap := p.WorkerLimits["background_heavy"]; cap > 0 && (limit == 0 || cap < limit) {
			return cap
		}
	}
	return limit
}

func (p Policy) fingerprint() (string, error) {
	canonical, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// Separate per-process caps from shared admission without trusting a second
// unbound hash. Reconstruct the other claim's full policy and prove its digest.
func (e entry) compatible(p *Policy, digest string) bool {
	if e.Policy == digest {
		return true
	}
	if p == nil || e.WorkerLimits == nil {
		return false
	}
	current, err := p.fingerprint()
	if err != nil || current != digest {
		return false
	}
	other := *p
	other.WorkerLimits = *e.WorkerLimits
	want, err := other.fingerprint()
	return err == nil && e.Policy == want
}
