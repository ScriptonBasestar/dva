package cirun

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// This is a hint, never an authorization to replace a log. A snapshot followed
// by a bounded stream of completed run IDs avoids walking the receipt tree.
// Old binaries and out-of-band edits are reconciled by a periodic full read.
const (
	logIndexName  = ".log-retention-v1"
	maxIndexBytes = 32 << 20
	indexLifetime = 7 * 24 * time.Hour
)

type logRow struct {
	Size    int64
	Disk    int64
	Last    time.Time
	Reason  string `json:",omitempty"`
	Success bool   `json:",omitempty"`
	Legacy  bool   `json:",omitempty"`
	Skip    bool   `json:",omitempty"`
}
type logIndex struct {
	Built time.Time
	Rows  map[string]logRow
}
type logChange struct {
	ID     string
	Size   int64
	Status string
}

// Append to an existing index only. A CI run never builds an inventory or
// waits for the maintainer. Loss of cache hints must not change CI results.
func noteLogChange(state, id, status string) {
	if requestStoreSupported() != nil || !safeID(id) {
		return
	}
	if err := appendLogChange(state, id, status); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "dva: log index update skipped; inventory will reconcile")
	}
}

func appendLogChange(state, id, status string) error {
	path := filepath.Join(state, logIndexName)
	f, err := openPrivateFile(path, os.O_WRONLY|os.O_APPEND)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := tryLock(f); err != nil {
		return err
	}
	base, err := os.OpenRoot(state)
	if err != nil {
		return err
	}
	defer func() { _ = base.Close() }()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() >= maxIndexBytes-1024 || !unchanged(base, logIndexName, info) {
		return errors.New("log index unavailable")
	}
	name := id + ".log"
	if status == "archived" {
		name += ".gz"
	}
	logs, err := logRoot(state)
	if err != nil {
		return err
	}
	defer func() { _ = logs.Close() }()
	log, err := logs.Lstat(name)
	if errors.Is(err, os.ErrNotExist) && status == "refresh" {
		return json.NewEncoder(f).Encode(logChange{ID: id, Status: status})
	}
	if err != nil {
		return err
	}
	if !log.Mode().IsRegular() {
		return os.ErrInvalid
	}
	return json.NewEncoder(f).Encode(logChange{id, log.Size(), status})
}

func inspectLog(state string, base, logs *os.Root, name string, info os.FileInfo, policy LogRetentionConfig, now time.Time) logRow {
	row := logRow{Disk: 0}
	if info.Mode().IsRegular() {
		row.Size = info.Size()
		var ok bool
		if row.Disk, ok = logAllocated(info); !ok {
			row.Disk = -1
		}
	}
	if !strings.HasSuffix(name, ".log") {
		return row
	}
	input, err := candidate(state, base, logs, strings.TrimSuffix(name, ".log"), policy, now)
	if err != nil && input.reason != "within_retention" {
		row.Reason = input.reason
		return row
	}
	row.Success = input.success
	row.Legacy = input.legacy
	row.Last = input.finished
	for _, v := range []os.FileInfo{input.log, input.report} {
		if v.ModTime().After(row.Last) {
			row.Last = v.ModTime()
		}
	}
	return row
}

func (idx *logIndex) refresh(state string, base, logs *os.Root, id string, policy LogRetentionConfig, now time.Time) error {
	for _, suffix := range []string{".log", ".log.gz"} {
		name := id + suffix
		info, err := logs.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			delete(idx.Rows, name)
			continue
		}
		if err != nil {
			return err
		}
		idx.Rows[name] = inspectLog(state, base, logs, name, info, policy, now)
	}
	return nil
}

func decodeLogIndex(file *os.File, now time.Time) (logIndex, map[string]string, bool) {
	var idx logIndex
	dec := json.NewDecoder(io.LimitReader(file, maxIndexBytes+1))
	if dec.Decode(&idx) != nil || idx.Rows == nil || idx.Built.After(now) || now.Sub(idx.Built) >= indexLifetime {
		return logIndex{}, nil, false
	}
	changes := map[string]string{}
	for {
		var event logChange
		err := dec.Decode(&event)
		if err == io.EOF {
			return idx, changes, true
		}
		if err != nil || !safeID(event.ID) {
			return logIndex{}, nil, false
		}
		changes[event.ID] = event.Status
	}
}

func policyInventory(state string, base, logs *os.Root, policy LogRetentionConfig, now time.Time, dry bool) (logIndex, string, error) {
	var idx logIndex
	var before os.FileInfo
	file, err := openJUnit(base, logIndexName)
	if err == nil {
		defer func() { _ = file.Close() }()
		before, err = file.Stat()
		if err != nil {
			return idx, "", err
		}
		if before.Mode().Perm() != 0600 {
			return idx, "", errors.New("unsafe log index mode")
		}
		if before.Size() < maxIndexBytes {
			cached, changes, ok := decodeLogIndex(file, now)
			if ok {
				for id, status := range changes {
					if err := cached.refresh(state, base, logs, id, policy, now); err != nil {
						return idx, "", err
					}
					if status == "no_savings" {
						name := id + ".log"
						if row, exists := cached.Rows[name]; exists {
							row.Skip = true
							cached.Rows[name] = row
						}
					}
				}
				if !dry && len(changes) > 0 {
					if err := saveLogIndex(state, base, cached, before); err != nil {
						return idx, "", err
					}
				}
				return cached, "incremental", nil
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return idx, "", err
	}
	idx = logIndex{Built: now, Rows: make(map[string]logRow)}
	entries, err := os.ReadDir(logs.Name())
	if err != nil {
		return idx, "", err
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return idx, "", err
		}
		idx.Rows[entry.Name()] = inspectLog(state, base, logs, entry.Name(), info, policy, now)
	}
	if !dry {
		if err := saveLogIndex(state, base, idx, before); err != nil {
			return idx, "", err
		}
	}
	return idx, "rebuild", nil
}

// Compact only the generation we read. A concurrent append wins over this
// compaction; the next tick will see both the old and the new changes.
func saveLogIndex(state string, base *os.Root, idx logIndex, before os.FileInfo) error {
	tmp, err := os.CreateTemp(state, ".log-index-*")
	if err != nil {
		return err
	}
	defer func() { _ = tmp.Close(); _ = os.Remove(tmp.Name()) }()
	if err := json.NewEncoder(tmp).Encode(idx); err != nil {
		return err
	}
	if n, err := tmp.Seek(0, io.SeekCurrent); err != nil {
		return err
	} else if n >= maxIndexBytes {
		fmt.Fprintln(os.Stderr, "dva: log index exceeds storage limit; skipping cache publication")
		return nil
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	name := filepath.Base(tmp.Name())
	if before == nil {
		if err := base.Link(name, logIndexName); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		return nil
	}
	current, err := openJUnit(base, logIndexName)
	if err != nil {
		return err
	}
	defer func() { _ = current.Close() }()
	if tryLock(current) != nil || !unchanged(base, logIndexName, before) {
		return nil
	}
	return base.Rename(name, logIndexName)
}

func (r *LogInventory) addUsage(size, disk int64) {
	r.Bytes += size
	if disk < 0 {
		r.Allocated = nil
	} else if r.Allocated != nil {
		*r.Allocated += disk
	}
}

func (r *LogInventory) setBudget() {
	used := r.Bytes
	r.BudgetBasis = "logical"
	if r.Allocated != nil {
		used = *r.Allocated
		r.BudgetBasis = "allocated"
	}
	r.OverBudget = used >= r.BudgetBytes
}

func (r *LogInventory) include(name string, row logRow, now time.Time) bool {
	r.addUsage(row.Size, row.Disk)
	id, raw := strings.CutSuffix(name, ".log")
	if !raw {
		return false
	}
	days := r.Policy.FailureDays
	if row.Success {
		days = r.Policy.SuccessDays
	}
	reason := row.Reason
	if reason == "" && row.Last.After(now.Add(-time.Duration(days)*24*time.Hour)) {
		reason = "within_retention"
	}
	if reason != "" {
		r.Protected++
		detail := r.Protection[reason]
		detail.Files++
		detail.Bytes += row.Size
		r.Protection[reason] = detail
		return false
	}
	if row.Legacy {
		r.Migrated++
	}
	r.Candidates++
	r.CandidateBytes += row.Size
	if len(r.Examples) < 5 && safeID(id) {
		r.Examples = append(r.Examples, id)
	}
	return row.Success && !row.Skip && row.Size > 4096 && safeID(id)
}

func selectPolicy(state string, base, logs *os.Root, result LogInventory, dry bool, now time.Time) (LogInventory, error) {
	policy := result.Policy
	idx, mode, err := policyInventory(state, base, logs, policy, now, dry)
	if err != nil {
		return result, err
	}
	result.IndexMode = mode
	names := slices.Sorted(maps.Keys(idx.Rows))
	choices := make([]string, 0, len(names))
	for _, name := range names {
		if result.include(name, idx.Rows[name], now) {
			choices = append(choices, name)
		}
	}
	result.setBudget()
	sort.SliceStable(choices, func(i, j int) bool {
		a, b := idx.Rows[choices[i]], idx.Rows[choices[j]]
		if result.OverBudget && !a.Last.Equal(b.Last) {
			return a.Last.Before(b.Last)
		}
		return a.Size > b.Size
	})
	remaining := int64(policy.AutomaticInputMiB) << 20
	for _, name := range choices {
		if len(result.PolicySelected) >= policy.AutomaticSuccessLimit || remaining <= 4096 {
			break
		}
		row := idx.Rows[name]
		if row.Size > remaining {
			continue
		}
		id := strings.TrimSuffix(name, ".log")
		// Never authorize archival from cached status, size or path.
		fresh, err := candidate(state, base, logs, id, policy, now)
		if err != nil || !fresh.success || fresh.log.Size() != row.Size || fresh.log.Size() <= 4096 {
			if !dry {
				noteLogChange(state, id, "refresh")
			}
			continue
		}
		result.PolicySelected = append(result.PolicySelected, id)
		remaining -= fresh.log.Size()
		result.PolicyInputBytes += fresh.log.Size()
		if dry {
			continue
		}
		fresh.requireSavings = true
		if err := archiveOne(base, logs, id, fresh); err != nil {
			if errors.Is(err, errNoSavings) {
				noteLogChange(state, id, "no_savings")
				continue
			}
			return result, fmt.Errorf("archive %s after %d successful archives: %w", id, len(result.PolicyArchived), err)
		}
		noteLogChange(state, id, "archived")
		result.PolicyArchived = append(result.PolicyArchived, id)
	}
	return result, nil
}
