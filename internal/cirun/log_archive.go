package cirun

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/statedir"
)

// LogRetentionConfig controls local CI log storage. Missing fields use defaults.
type LogRetentionConfig struct {
	AutomaticSuccessLimit int `json:"automatic_success_limit"`
	SuccessDays           int `json:"success_days"`
	FailureDays           int `json:"failure_days"`
	BudgetMiB             int `json:"budget_mib"`
}

func LoadLogRetentionConfig() (LogRetentionConfig, error) {
	cfg := LogRetentionConfig{SuccessDays: 7, FailureDays: 30, BudgetMiB: 1024}
	root := os.Getenv("XDG_CONFIG_HOME")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return cfg, err
		}
		root = filepath.Join(home, ".config")
	}
	base, err := os.OpenRoot(filepath.Join(root, "dva"))
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	defer func() { _ = base.Close() }()
	f, err := openJUnit(base, "ci-log-retention.json")
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return cfg, err
	}
	if info.Size() > 65536 || info.Mode().Perm()&0022 != 0 {
		return cfg, errors.New("unsafe CI log configuration")
	}
	dec := json.NewDecoder(io.LimitReader(f, 65537))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return cfg, errors.New("expected CI log settings object")
	}
	fields := map[string]*int{"automatic_success_limit": &cfg.AutomaticSuccessLimit, "success_days": &cfg.SuccessDays, "failure_days": &cfg.FailureDays, "budget_mib": &cfg.BudgetMiB}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return cfg, err
		}
		name, ok := key.(string)
		dst := fields[name]
		if !ok || dst == nil {
			return cfg, fmt.Errorf("invalid or duplicate CI log setting %q", name)
		}
		minValue, maxValue := 1, 36500
		switch name {
		case "budget_mib":
			maxValue = 1048576
		case "automatic_success_limit":
			minValue, maxValue = 0, 5
		}
		value := -1
		if err := dec.Decode(&value); err != nil || value < minValue || value > maxValue {
			return cfg, fmt.Errorf("invalid CI log setting %s", name)
		}
		*dst = value
		delete(fields, name)
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return cfg, errors.New("invalid CI log settings")
	}
	if _, err := dec.Token(); err != io.EOF {
		return cfg, errors.New("trailing CI log settings")
	}
	return cfg, nil
}

// ReadStoredLog supports archives only when the original log is absent.
func ReadStoredLog(dir, id string) ([]byte, error) {
	data, err := ReadLog(dir, id)
	if !errors.Is(err, os.ErrNotExist) {
		return data, err
	}
	if !safeID(id) {
		return nil, errors.New("invalid ci run id")
	}
	state, err := stateDirectory(dir)
	if err != nil {
		return nil, err
	}
	root, err := logRoot(state)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	f, err := openJUnit(root, id+".log.gz")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	reader, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	return boundedLog(reader)
}

// Only archive logs that the CLI can decompress within the same memory bound.
const maxArchivedLog = 64 << 20

func boundedLog(reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxArchivedLog+1))
	if len(data) > maxArchivedLog {
		return nil, errors.New("oversized CI log archive")
	}
	return data, err
}

func logRoot(state string) (*os.Root, error) {
	path := filepath.Join(state, "logs")
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || !fileOwned(info) || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe CI logs directory")
	}
	return os.OpenRoot(path)
}

type ProtectionSummary struct {
	Files int   `json:"files"`
	Bytes int64 `json:"logical_bytes"`
}

type LogInventory struct {
	Allocated   *int64                       `json:"allocated_bytes_before"`
	BudgetBytes int64                        `json:"budget_bytes"`
	BudgetBasis string                       `json:"budget_basis"`
	Protection  map[string]ProtectionSummary `json:"protection"`
	Migrated    int                          `json:"eligible_legacy_paths"`

	Policy         LogRetentionConfig `json:"policy"`
	Bytes          int64              `json:"logical_bytes_before"`
	OverBudget     bool               `json:"over_budget_before"`
	Candidates     int                `json:"candidates"`
	CandidateBytes int64              `json:"candidate_bytes"`
	PolicySelected []string           `json:"policy_selected,omitempty"`
	PolicyArchived []string           `json:"policy_archived,omitempty"`
	Examples       []string           `json:"sample_run_ids"`
	Protected      int                `json:"protected"`
	Archived       string             `json:"archived,omitempty"`
}

type archiveInput struct {
	log, report             os.FileInfo
	success, requireSavings bool
	legacy                  bool
	reason                  string
}

// Match only the historical sibling link created by the DVA state migration.
// The receipt is never used to choose the file opened or replaced.
func matchesLegacyLog(state, id, recorded string, opened os.FileInfo) bool {
	tool := filepath.Dir(state)
	group := filepath.Dir(tool)
	if filepath.Base(state) != "ci" || filepath.Base(tool) != statedir.Tool || filepath.Base(group) != statedir.Group {
		return false
	}
	alias := filepath.Join(filepath.Dir(group), statedir.Tool)
	if recorded != filepath.Join(alias, "ci", "logs", id+".log") {
		return false
	}
	link, err := os.Lstat(alias)
	if err != nil || link.Mode()&os.ModeSymlink == 0 || !fileOwned(link) {
		return false
	}
	dest, err := os.Readlink(alias)
	if err != nil || (dest != filepath.Join(statedir.Group, statedir.Tool) && dest != tool) {
		return false
	}
	for _, path := range []string{group, tool, state} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || !fileOwned(info) || info.Mode().Perm()&0022 != 0 {
			return false
		}
	}
	info, err := os.Lstat(recorded)
	return err == nil && info.Mode().IsRegular() && os.SameFile(info, opened)
}

func candidate(state string, base, logs *os.Root, id string, policy LogRetentionConfig, now time.Time) (archiveInput, error) {
	input := archiveInput{reason: "invalid_id"}
	if !safeID(id) {
		return input, os.ErrInvalid
	}
	input.reason = "archive_present_or_inaccessible"
	if _, err := logs.Lstat(id + ".log.gz"); !errors.Is(err, os.ErrNotExist) {
		return input, errors.New("existing or inaccessible archive")
	}
	input.reason = "unsafe_or_unsupported_log"
	raw, err := openJUnit(logs, id+".log")
	if err != nil {
		return input, err
	}
	defer func() { _ = raw.Close() }()
	input.log, err = raw.Stat()
	if err != nil || input.log.Mode().Perm()&0077 != 0 || input.log.Size() <= 0 || input.log.Size() > maxArchivedLog {
		return input, errors.New("unsupported raw log")
	}
	input.reason = "missing_or_unsafe_receipt"
	receipt, err := openJUnit(base, id+".json")
	if err != nil {
		return input, err
	}
	defer func() { _ = receipt.Close() }()
	input.report, err = receipt.Stat()
	if err != nil || input.report.Size() > 16<<20 || input.report.Mode().Perm()&0077 != 0 {
		return input, errors.New("unsupported receipt")
	}
	input.reason = "invalid_receipt"
	var r struct {
		ID       string    `json:"id"`
		Status   string    `json:"status"`
		LogPath  string    `json:"log_path"`
		Finished time.Time `json:"finished_at"`
	}
	dec := json.NewDecoder(receipt)
	if err := dec.Decode(&r); err != nil {
		return input, err
	}
	if _, err := dec.Token(); err != io.EOF || r.ID != id || r.Finished.IsZero() {
		return input, errors.New("unverified receipt")
	}
	if r.LogPath != filepath.Join(state, "logs", id+".log") {
		if !matchesLegacyLog(state, id, r.LogPath, input.log) {
			input.reason = "path_mismatch"
			return input, errors.New("unverified receipt path")
		}
		input.legacy = true
	}
	input.reason = "non_terminal_or_unsupported_status"
	days := policy.SuccessDays
	switch r.Status {
	case "failed":
		days = policy.FailureDays
	case "succeeded":
		input.success = true
	default:
		return input, errors.New("not a completed CI run")
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	if r.Finished.After(cutoff) || input.log.ModTime().After(cutoff) || input.report.ModTime().After(cutoff) {
		input.reason = "within_retention"
		return input, errors.New("within retention window")
	}
	return input, nil
}

// ManageLogs previews unless a single run ID was explicitly selected.
func ManageLogs(dir, id string, dry bool, now time.Time) (LogInventory, error) {
	return manageLogs(dir, id, dry, false, now)
}

// ApplyLogPolicy selects only old successful runs under an explicit per-call cap.
func ApplyLogPolicy(dir string, dry bool, now time.Time) (LogInventory, error) {
	return manageLogs(dir, "", dry, true, now)
}

func manageLogs(dir, id string, dry, apply bool, now time.Time) (LogInventory, error) {
	var result LogInventory
	policy, err := LoadLogRetentionConfig()
	if err != nil {
		return result, err
	}
	if apply && policy.AutomaticSuccessLimit == 0 {
		return result, errors.New("automatic_success_limit is disabled")
	}
	type selection struct {
		id    string
		input archiveInput
	}
	var choices []selection
	result.Policy = policy
	result.Protection = make(map[string]ProtectionSummary)
	result.BudgetBytes = int64(policy.BudgetMiB) << 20
	result.Allocated = new(int64)
	state, err := stateDirectory(dir)
	if err != nil {
		return result, err
	}
	base, err := os.OpenRoot(state)
	if err != nil {
		return result, err
	}
	defer func() { _ = base.Close() }()
	logs, err := logRoot(state)
	if err != nil {
		return result, err
	}
	defer func() { _ = logs.Close() }()
	entries, err := os.ReadDir(logs.Name())
	if err != nil {
		return result, err
	}
	for _, entry := range entries {
		name := entry.Name()
		info, err := entry.Info()
		if err != nil {
			return result, err
		}
		if info.Mode().IsRegular() {
			result.Bytes += info.Size()
			if n, ok := logAllocated(info); !ok {
				result.Allocated = nil
			} else if result.Allocated != nil {
				*result.Allocated += n
			}
		}
		if !strings.HasSuffix(name, ".log") || id != "" {
			continue
		}
		run := strings.TrimSuffix(name, ".log")
		input, err := candidate(state, base, logs, run, policy, now)
		if err != nil {
			result.Protected++
			detail := result.Protection[input.reason]
			detail.Files++
			if info.Mode().IsRegular() {
				detail.Bytes += info.Size()
			}
			result.Protection[input.reason] = detail
			continue
		}
		if input.legacy {
			result.Migrated++
		}
		if apply && input.success && input.log.Size() > 4096 {
			choices = append(choices, selection{run, input})
		}
		result.Candidates++
		result.CandidateBytes += input.log.Size()
		if len(result.Examples) < 5 {
			result.Examples = append(result.Examples, run)
		}
	}
	used := result.Bytes
	result.BudgetBasis = "logical"
	if result.Allocated != nil {
		used = *result.Allocated
		result.BudgetBasis = "allocated"
	}
	result.OverBudget = used >= result.BudgetBytes
	if apply {
		// ReadDir orders names, so ties remain deterministic.
		sort.SliceStable(choices, func(i, j int) bool { return choices[i].input.log.Size() > choices[j].input.log.Size() })
		for _, item := range choices[:min(len(choices), policy.AutomaticSuccessLimit)] {
			result.PolicySelected = append(result.PolicySelected, item.id)
			if dry {
				continue
			}
			fresh, err := candidate(state, base, logs, item.id, policy, now)
			if err != nil || !fresh.success || !unchanged(base, item.id+".json", item.input.report) || !unchanged(logs, item.id+".log", item.input.log) {
				return result, fmt.Errorf("policy candidate changed: %s", item.id)
			}
			fresh.requireSavings = true
			if err := archiveOne(base, logs, item.id, fresh); err != nil {
				if errors.Is(err, errNoSavings) {
					continue
				}
				return result, fmt.Errorf("archive %s after %d successful archives: %w", item.id, len(result.PolicyArchived), err)
			}
			result.PolicyArchived = append(result.PolicyArchived, item.id)
		}
	}
	if id == "" {
		return result, nil
	}
	input, err := candidate(state, base, logs, id, policy, now)
	if err != nil {
		return result, fmt.Errorf("log not eligible: %w", err)
	}
	if input.legacy {
		result.Migrated = 1
	}
	result.Candidates = 1
	result.Examples = []string{id}
	result.CandidateBytes = input.log.Size()
	if dry {
		return result, nil
	}
	if err := archiveOne(base, logs, id, input); err != nil {
		return result, err
	}
	result.Archived = id
	return result, nil
}

func unchanged(root *os.Root, name string, before os.FileInfo) bool {
	f, err := openJUnit(root, name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	return err == nil && os.SameFile(info, before) && info.ModTime().Equal(before.ModTime()) && info.Size() == before.Size() && info.Mode() == before.Mode()
}

var errNoSavings = errors.New("archive does not reduce storage")

func archiveOne(base, logs *os.Root, id string, input archiveInput) error {
	name := id + ".log"
	raw, err := openJUnit(logs, name)
	if err != nil {
		return err
	}
	defer func() { _ = raw.Close() }()
	opened, err := raw.Stat()
	if err != nil || !os.SameFile(opened, input.log) {
		return errors.New("raw log changed before compression")
	}
	if err := tryLock(raw); err != nil {
		return err
	}
	data, err := boundedLog(raw)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(logs.Name(), ".archive-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	defer func() { _ = tmp.Close() }()
	w := gzip.NewWriter(tmp)
	if _, err := w.Write(data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	reader, err := gzip.NewReader(tmp)
	if err != nil {
		return err
	}
	verified, err := boundedLog(reader)
	if err != nil {
		return err
	}
	if err := reader.Close(); err != nil {
		return err
	}
	saved, err := tmp.Stat()
	if err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if input.success && input.requireSavings {
		before, ok := logAllocated(input.log)
		after, known := logAllocated(saved)
		if saved.Size() >= input.log.Size() || (ok && known && after >= before) {
			return errNoSavings
		}
	}
	if !bytes.Equal(data, verified) {
		return errors.New("CI archive verification failed")
	}
	if !unchanged(base, id+".json", input.report) || !unchanged(logs, name, input.log) {
		return errors.New("CI evidence changed during compression")
	}
	if err := logs.Link(filepath.Base(tmp.Name()), name+".gz"); err != nil {
		return err
	}
	if err := logs.Remove(filepath.Base(tmp.Name())); err != nil {
		return err
	}
	directory, err := logs.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = directory.Close() }()
	if err := directory.Sync(); err != nil {
		return err
	}
	if !unchanged(logs, name+".gz", saved) || !unchanged(logs, name, input.log) || !unchanged(base, id+".json", input.report) {
		return errors.New("CI evidence changed before replacement; both copies retained")
	}
	return logs.Remove(name)
}
