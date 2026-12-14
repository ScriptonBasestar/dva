package cirun

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type StatusResult struct {
	Removed  []string          `json:"removed"`
	Reports  []Report          `json:"reports"`
	Versions map[string]string `json:"versions"`
}

func statusRoot(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return filepath.Clean(path)
}

// StatusForRoots keeps Status's read-only contract. Terminal receipts are
// atomically replaced by writeReport. A scope-bound version lets a consumer
// skip unchanged files, including files outside the requested worktrees.
// Waiting and running receipts must always recheck their live locks.
func StatusForRoots(dir string, roots []string, known map[string]string) (StatusResult, error) {
	var result StatusResult
	state, err := stateDirectory(dir)
	if err != nil {
		return StatusResult{}, err
	}
	scope := map[string]bool{}
	for _, root := range roots {
		if !filepath.IsAbs(root) {
			return StatusResult{}, fmt.Errorf("CI status root must be absolute: %q", root)
		}
		scope[statusRoot(root)] = true
	}
	missing := make(map[string]bool, len(known))
	if known != nil {
		result.Removed = []string{}
		for version := range known {
			missing[version] = true
		}
		result.Versions = map[string]string{}
		result.Reports = []Report{}
	}
	entries, err := os.ReadDir(state)
	if os.IsNotExist(err) {
		entries = nil
		err = nil
	}
	if err != nil {
		return StatusResult{}, err
	}
	result.Reports = []Report{}
	keys := make([]string, 0, len(scope))
	for root := range scope {
		keys = append(keys, root)
	}
	sort.Strings(keys)
	prefix := sha256.Sum256([]byte("status-v1\x00" + state + "\x00" + strings.Join(keys, "\x00")))
	matches := map[string]bool{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		var version string
		if known != nil && entry.Type().IsRegular() {
			info, err := entry.Info()
			if err != nil {
				return StatusResult{}, err
			}
			version = fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%x:%s:%d:%d", prefix, entry.Name(), info.Size(), info.ModTime().UnixNano())))
			if missing[version] {
				delete(missing, version)
				continue
			}
		}
		path := filepath.Join(state, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return StatusResult{}, err
		}
		var r Report
		if err = json.Unmarshal(raw, &r); err != nil {
			return StatusResult{}, err
		}
		root := r.Root
		if r.Request != nil && r.Request.ID != "" && r.Request.Root != "" {
			root = r.Request.Root
		}
		if len(scope) > 0 {
			match, ok := matches[root]
			if !ok {
				match = filepath.IsAbs(root) && scope[statusRoot(root)]
				matches[root] = match
			}
			if !match {
				if version != "" {
					result.Versions[version] = ""
				}
				continue
			}
		}
		if version != "" && r.Status != "running" && r.Status != "waiting" {
			result.Versions[version] = r.ID
		}
		r, err = liveReport(state, path, r)
		if err != nil {
			return StatusResult{}, err
		}
		result.Reports = append(result.Reports, r)
	}
	for version := range missing {
		result.Removed = append(result.Removed, version)
	}
	sort.Strings(result.Removed)
	sort.Slice(result.Reports, func(i, j int) bool { return result.Reports[i].StartedAt.After(result.Reports[j].StartedAt) })
	return result, nil
}
