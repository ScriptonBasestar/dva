package cirun

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	metricsLedgerName = ".metrics-export-v1"
	metricsLockName   = ".metrics-export-v1.lock"
	// maxMetricsLedger bounds the ledger; one receipt ID costs about 35 bytes.
	maxMetricsLedger = 32 << 20
)

// Test seam: no local file can stand in for one on an unreachable mount.
var createMetricsLedger = truncatePrivateFile

// ErrMetricsBusy means another process is exporting. Its caller skips: the receipts stay on
// disk, so the next export finds them.
var ErrMetricsBusy = errors.New("another metrics export is running")

// MetricsOutbox selects the finished receipts one destination has not received. The receipts
// are the queue, and the ledger beside them only names the delivered ones, so an export that
// fails or never starts loses nothing.
type MetricsOutbox struct {
	state  string
	lock   *os.File
	ledger metricsLedger
	sent   map[string]bool
}

type metricsLedger struct {
	Destination string    `json:"destination"`
	Since       time.Time `json:"since"`
	RetryAfter  time.Time `json:"retry_after,omitzero"`
	Sent        []string  `json:"sent"`
}

// MetricsBatch is one selection. Skipped receipts carry no measurement of this host and need
// no second look.
type MetricsBatch struct {
	Runs       []Report
	Skipped    []string
	Unreadable int
	// More reports that the limit, not the end of the receipts, ended the selection.
	More bool
}

// OpenMetricsOutbox reads the ledger of destination, or starts one at since when the ledger
// belongs to another destination. readOnly takes no lock and writes nothing.
func OpenMetricsOutbox(dir, destination string, since time.Time, readOnly bool) (*MetricsOutbox, error) {
	state, err := stateDirectory(dir)
	if err != nil {
		return nil, err
	}
	o := &MetricsOutbox{state: state, sent: map[string]bool{}}
	if !readOnly {
		if err := o.acquire(); err != nil {
			return nil, err
		}
	}
	if err := o.load(); err != nil {
		return nil, errors.Join(err, o.Close())
	}
	if o.ledger.Destination != destination {
		o.ledger = metricsLedger{Destination: destination, Since: since}
		// Recorded before anything is sent, so editing the settings cannot move it later.
		if !readOnly {
			if err := o.save(); err != nil {
				return nil, errors.Join(err, o.Close())
			}
		}
	}
	for _, id := range o.ledger.Sent {
		o.sent[id] = true
	}
	return o, nil
}

func (o *MetricsOutbox) acquire() error {
	if err := requestStoreSupported(); err != nil {
		return err
	}
	dir, err := openSummaryState(o.state)
	if err != nil {
		return err
	}
	if err := dir.Close(); err != nil {
		return err
	}
	lock, err := openPrivateFile(filepath.Join(o.state, metricsLockName), os.O_RDWR)
	if errors.Is(err, os.ErrNotExist) {
		lock, err = truncatePrivateFile(filepath.Join(o.state, metricsLockName))
	}
	if err != nil {
		return err
	}
	if err := tryLock(lock); err != nil {
		if lockContended(err) {
			err = ErrMetricsBusy
		}
		return errors.Join(err, lock.Close())
	}
	o.lock = lock
	return nil
}

func (o *MetricsOutbox) load() error {
	f, err := openPrivateFile(filepath.Join(o.state, metricsLedgerName), os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read metrics ledger: %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxMetricsLedger+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("read metrics ledger: %w", err)
	}
	// Starting over from a damaged ledger would send delivered runs again.
	if len(data) > maxMetricsLedger || json.Unmarshal(data, &o.ledger) != nil {
		return fmt.Errorf("metrics ledger %s is damaged", filepath.Join(o.state, metricsLedgerName))
	}
	return nil
}

// RetryAfter is when an automatic export may try this destination again after a failure.
func (o *MetricsOutbox) RetryAfter() time.Time { return o.ledger.RetryAfter }

// Select returns at most limit undelivered runs, oldest first. An earlier since moves the
// ledger's starting point back for this selection only.
func (o *MetricsOutbox) Select(ctx context.Context, since time.Time, limit int) (MetricsBatch, error) {
	var batch MetricsBatch
	if since.IsZero() || since.After(o.ledger.Since) {
		since = o.ledger.Since
	}
	dir, err := openSummaryState(o.state)
	if errors.Is(err, os.ErrNotExist) {
		return batch, nil
	}
	if err != nil {
		return batch, err
	}
	defer func() { _ = dir.Close() }()
	names, err := o.candidates(ctx, dir, since)
	if err != nil {
		return batch, err
	}
	var buf bytes.Buffer
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return batch, err
		}
		item := readReceiptInto(dir, name, &buf)
		r := item.report
		switch {
		case item.reason != "":
			batch.Unreadable++
		case r.FinishedAt.IsZero() || r.FinishedAt.Before(since):
			// Still running, or finished before the export was turned on.
		case !finalStatus(r.Status):
			// The receipt can still change, so it is neither selected nor marked.
		case r.SharedRun != "" || r.Status == "busy" || temporaryRoot(r.Root):
			// A shared receipt repeats a run another worker measured, a busy one ran nothing, and
			// every temporary checkout would start time series that never continue.
			batch.Skipped = append(batch.Skipped, r.ID)
		case len(batch.Runs) == limit:
			batch.More = true
			return batch, nil
		default:
			batch.Runs = append(batch.Runs, r)
		}
	}
	return batch, nil
}

func finalStatus(status string) bool {
	return status != "" && status != "running" && status != "waiting"
}

// temporaryRoot compares paths only: the directory is usually gone when the run is exported.
func temporaryRoot(root string) bool {
	for _, dir := range []string{os.TempDir(), "/tmp", "/private/tmp", "/var/folders", "/private/var/folders"} {
		rel, err := filepath.Rel(dir, root)
		if err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// candidates lists the undelivered receipts written since, oldest first. A receipt's last
// write is never earlier than its finish, so the file time alone rules out old receipts and
// the history stays unread.
func (o *MetricsOutbox) candidates(ctx context.Context, dir *os.File, since time.Time) ([]string, error) {
	type candidate struct {
		name string
		at   time.Time
	}
	var found []candidate
	present := map[string]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		entries, err := dir.ReadDir(1024)
		for _, entry := range entries {
			id, ok := strings.CutSuffix(entry.Name(), ".json")
			if !ok || !safeID(id) {
				continue
			}
			if o.sent[id] {
				present[id] = true
				continue
			}
			info, err := entry.Info()
			if err != nil || info.ModTime().Before(since.Truncate(time.Second)) {
				continue
			}
			found = append(found, candidate{entry.Name(), info.ModTime()})
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	// A deleted receipt cannot be selected again, so its ID can leave the ledger.
	o.sent = present
	slices.SortFunc(found, func(a, b candidate) int {
		return cmp.Or(a.at.Compare(b.at), strings.Compare(a.name, b.name))
	})
	names := make([]string, len(found))
	for i, c := range found {
		names[i] = c.name
	}
	return names, nil
}

// MarkSent records delivered runs and clears the retry delay.
func (o *MetricsOutbox) MarkSent(ids []string) error {
	for _, id := range ids {
		o.sent[id] = true
	}
	o.ledger.RetryAfter = time.Time{}
	return o.save()
}

// Delay keeps automatic exports away from a destination that just failed.
func (o *MetricsOutbox) Delay(until time.Time) error {
	o.ledger.RetryAfter = until
	return o.save()
}

func (o *MetricsOutbox) save() error {
	if o.lock == nil {
		return errors.New("metrics ledger is open for reading only")
	}
	o.ledger.Sent = make([]string, 0, len(o.sent))
	for id := range o.sent {
		o.ledger.Sent = append(o.ledger.Sent, id)
	}
	slices.Sort(o.ledger.Sent)
	data, err := json.Marshal(o.ledger)
	if err != nil {
		return err
	}
	path := filepath.Join(o.state, metricsLedgerName)
	f, err := createMetricsLedger(path + ".tmp")
	if err != nil {
		return fmt.Errorf("write metrics ledger: %w", err)
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return fmt.Errorf("write metrics ledger: %w", err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("write metrics ledger: %w", err)
	}
	return nil
}

// Close releases the lock.
func (o *MetricsOutbox) Close() error {
	if o.lock == nil {
		return nil
	}
	lock := o.lock
	o.lock = nil
	return errors.Join(unlock(lock), lock.Close())
}
