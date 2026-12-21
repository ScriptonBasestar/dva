package cirun

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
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
	return scanStatus(dir, roots, known, nil)
}

func scanStatus(dir string, roots []string, known map[string]string, index *terminalIndex) (StatusResult, error) {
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
	// Bound decoded reports in memory even when almost all receipts belong
	// to other worktrees. Keep lock probes, delta bookkeeping and errors in
	// directory order, independent of worker completion order.
	for chunk := range slices.Chunk(entries, statusBatchSize) {
		batch := make([]statusReceipt, 0, len(chunk))
		for _, entry := range chunk {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			var version string
			if index != nil && entry.Type().IsRegular() {
				info, err := entry.Info()
				if err != nil {
					return StatusResult{}, err
				}
				version = receiptIdentity(info)
				if version != "" && index.previous[version] {
					index.current[version] = true
					continue
				}
			} else if known != nil && entry.Type().IsRegular() {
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
			batch = append(batch, statusReceipt{path: filepath.Join(state, entry.Name()), version: version})
		}
		readStatusBatch(batch)
		for i := range batch {
			item := &batch[i]
			if item.err != nil {
				return StatusResult{}, item.err
			}
			r, version := *item.report, item.version
			item.report = nil
			if index != nil {
				// Unknown states and legacy waiting receipts must be observed
				// on every query. Do not cache a liveness-derived stale state.
				if terminalReceipt(r) {
					if version != "" {
						index.current[version] = true
					}
					continue
				}
				version = ""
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
			r, err = liveReport(state, item.path, r)
			if err != nil {
				return StatusResult{}, err
			}
			if index == nil || !terminalReceipt(r) {
				result.Reports = append(result.Reports, r)
			}
		}
	}
	for version := range missing {
		result.Removed = append(result.Removed, version)
	}
	sort.Strings(result.Removed)
	sort.Slice(result.Reports, func(i, j int) bool { return result.Reports[i].StartedAt.After(result.Reports[j].StartedAt) })
	return result, nil
}

const statusBatchSize = 64

type statusReceipt struct {
	path, version string
	report        *Report
	err           error
}

func readStatusBatch(batch []statusReceipt) {
	workers := min(4, runtime.GOMAXPROCS(0), len(batch))
	// Receipts vary widely in size. Let the next available worker take
	// each file while the caller still consumes results in directory order.
	var next atomic.Uint64
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				i := int(next.Add(1) - 1)
				if i >= len(batch) {
					return
				}
				item := &batch[i]
				raw, err := os.ReadFile(item.path)
				if err != nil {
					item.err = err
					continue
				}
				item.report = new(Report)
				// Report.UnmarshalJSON already validates the complete JSON
				// document via json.Unmarshal into its wire type. Avoid a
				// second scan of every receipt, even for unrelated roots.
				item.err = item.report.UnmarshalJSON(raw)
			}
		})
	}
	wg.Wait()
}
