package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// TrackerRecord is what --report did in the issue tracker. What `dva ci` sent is added
// to the receipt after the run; dva validate and dva doctor only print it. Nothing in it
// decides a verdict or an exit code. The types are plain because cirun does not import the
// tracker package.
type TrackerRecord struct {
	// Skipped says why nothing was reported. It appears only in the
	// command's own output, as a preview does: a receipt records a send alone.
	Skipped string         `json:"skipped,omitempty"`
	Items   []TrackerItem  `json:"items,omitempty"`
	Errors  []TrackerError `json:"errors,omitempty"`
}

// TrackerItem is the outcome of one reported problem.
type TrackerItem struct {
	Fingerprint string `json:"fingerprint"`
	Subject     string `json:"subject,omitempty"`
	Outcome     string `json:"outcome"`
	ID          string `json:"id,omitempty"`
	URL         string `json:"url,omitempty"`
	// State and LookupError are filled by `dva ci status --with-tracker` for its output.
	// They are read from the tracker then, and no receipt keeps them.
	State       string        `json:"state,omitempty"`
	LookupError *TrackerError `json:"lookup_error,omitempty"`
}

// TrackerError is one tracker failure, already redacted.
type TrackerError struct {
	Fingerprint string `json:"fingerprint,omitempty"`
	Kind        string `json:"kind"`
	Message     string `json:"message"`
}

// trackerRecordWait is how long RecordTracker waits for another one.
const trackerRecordWait = 5 * time.Second

// RecordTracker sets the tracker field of a finished receipt. It reads the
// receipt again and changes nothing else. A receipt that is gone, unfinished or
// of another run is left alone. One lock for all receipts keeps two writers from
// losing each other's change, and leaves no lock file per run.
func RecordTracker(dir, id string, record TrackerRecord) error {
	if !safeID(id) {
		return errors.New("invalid ci run id")
	}
	state, err := stateDirectory(dir)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), trackerRecordWait)
	defer cancel()
	lock, _, err := waitLock(ctx, state, "tracker", "receipts")
	if err != nil {
		return fmt.Errorf("lock the receipt: %w", err)
	}
	defer releaseLock(lock)
	data, err := os.ReadFile(filepath.Join(state, id+".json"))
	if err != nil {
		return err
	}
	var report Report
	if err := json.Unmarshal(data, &report); err != nil {
		return err
	}
	if report.ID != id || report.FinishedAt.IsZero() {
		return errors.New("not the receipt of a finished run")
	}
	report.Tracker = &record
	return writeReport(state, report)
}

// ReadLogBounded returns the whole log of a run when it is a regular file of at
// most limit bytes, or an archive that expands to no more. It never returns a
// part of a log: a cut made before redaction could keep half of a secret.
func ReadLogBounded(dir, id string, limit int64) ([]byte, error) {
	if !safeID(id) {
		return nil, errors.New("invalid ci run id")
	}
	state, err := stateDirectory(dir)
	if err != nil {
		return nil, err
	}
	data, err := readRegularLog(filepath.Join(state, "logs", id+".log"), limit)
	if !errors.Is(err, os.ErrNotExist) {
		return data, err
	}
	data, err = readArchivedLog(dir, id)
	if err == nil && int64(len(data)) > limit {
		return nil, fmt.Errorf("CI log is larger than %d bytes", limit)
	}
	return data, err
}

func readRegularLog(path string, limit int64) ([]byte, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("CI log is not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	opened, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(before, opened) {
		return nil, errors.New("CI log changed while it was opened")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("CI log is larger than %d bytes", limit)
	}
	return data, nil
}
