package cirun

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"
)

const queuePolicyEnv = "DVA_CI_QUEUE_POLICY"
const priorityPolicyEnv = "DVA_CI_QUEUE_PRIORITY_POLICY"

// Resolve on intake only. A join or retry retains the original scheduling
// decision, independent of later host configuration or drain environment.
func (r *QueueRequestRecord) setPriority(request, profile string) error {
	host, err := repositoryPriority(r.CommonDir)
	if err != nil {
		return fmt.Errorf("%s: %w", queuePolicyEnv, err)
	}
	mode := os.Getenv(priorityPolicyEnv)
	if mode != "" && mode != "standard" && mode != "purpose" {
		return errors.New(priorityPolicyEnv + " must be standard or purpose")
	}
	r.WeightedTurns = mode == "purpose"
	// Only a caller can request urgent. Keep older profile declarations usable.
	if profile == "urgent" {
		profile = "high"
	}
	// Explicit requests win. Required work outranks background defaults,
	// while an explicitly prioritized profile can opt out of the bulk tier.
	switch {
	case request != "":
		r.QueuePriority, r.PrioritySource = request, "request"
	case r.QueuePurpose == "user" && r.Executor == "" && r.FederationScope == "":
		r.QueuePriority, r.PrioritySource = "high", "purpose"
	case mode == "purpose" && r.QueuePurpose == "required" && r.Profile != "integrate":
		r.QueuePriority, r.PrioritySource = "high", "purpose"
	case profile != "":
		r.QueuePriority, r.PrioritySource = profile, "profile"
	case mode == "purpose" && r.QueuePurpose == "optional" && (r.Profile == "full" || r.Profile == "audit"):
		r.QueuePriority, r.PrioritySource = "low", "purpose"
	case mode == "" && r.QueuePurpose == "optional":
		r.QueuePriority, r.PrioritySource = "low", "purpose"
	case mode == "" && r.QueuePurpose == "required" && r.Profile != "integrate":
		r.QueuePriority, r.PrioritySource = "high", "purpose"
	case host != "":
		r.QueuePriority, r.PrioritySource = host, "repository"
	default:
		r.QueuePriority, r.PrioritySource = "normal", "default"
	}
	return validateQueuePriority(r.QueuePriority)
}

func validateQueuePriority(priority string) error {
	switch priority {
	case "low", "normal", "high", "urgent":
		return nil
	}
	return errors.New("invalid queue priority")
}

func repositoryPriority(common string) (string, error) {
	path, set := os.LookupEnv(queuePolicyEnv)
	if !set {
		return "", nil
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("expected absolute file path")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("expected regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	fields, err := policyObject(data)
	if err != nil {
		return "", err
	}
	if len(fields) != 2 || string(fields["version"]) != "1" || fields["repositories"] == nil {
		return "", errors.New("expected version 1 and repositories")
	}
	repos, err := policyObject(fields["repositories"])
	if err != nil {
		return "", fmt.Errorf("repositories: %w", err)
	}
	var result string
	for root, raw := range repos {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return "", fmt.Errorf("expected clean absolute checkout path, got %q", root)
		}
		var p string
		if json.Unmarshal(raw, &p) != nil || (p != "low" && p != "normal" && p != "high") {
			return "", fmt.Errorf("invalid repository priority for %q", root)
		}
		// Never infer a parent checkout from an unrelated separate Git directory.
		if filepath.Join(root, ".git") == common {
			result = p
		}
	}
	return result, nil
}

// Decode one object without accepting duplicate keys or trailing documents.
func policyObject(data []byte) (map[string]json.RawMessage, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("expected UTF-8 JSON")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("expected JSON object")
	}
	result := map[string]json.RawMessage{}
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok || result[key] != nil {
			return nil, fmt.Errorf("invalid or duplicate key %q", key)
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, err
		}
		result[key] = raw
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("unexpected trailing data")
	}
	return result, nil
}

// PriorityObservation uses the same clock and ranks as the drain scheduler.
type PriorityObservation struct {
	Base         string `json:"base"`
	Source       string `json:"source"`
	Effective    string `json:"effective,omitempty"`
	RepositoryID string `json:"repository_local_id,omitempty"`
}

func (r *QueueRequestRecord) PriorityAt(now time.Time) PriorityObservation {
	p := PriorityObservation{Base: r.QueuePriority, Source: r.PrioritySource}
	if p.Base == "" {
		p.Base = "normal"
	}
	if p.Source == "" {
		p.Source = "unknown"
	}
	if r.CommonDir != "" {
		p.RepositoryID = localCloneID(r.CommonDir)
	}
	if r.State == RequestPending {
		p.Effective = [...]string{"low", "normal", "high", "urgent"}[queuePriorityAt(*r, now)]
	}
	return p
}
