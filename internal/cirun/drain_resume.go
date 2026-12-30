package cirun

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The drain lock serializes writers. Only request IDs survive a slice:
// never restore a decision, a lease, a host sample or a queue record.
// Leave room between productive drains on the quarter-hour scheduler.
const drainTurnBudget = 12 * time.Minute
const scanSlice = 2 * time.Minute
const maxScanBytes = 8 << 20

var errTurnEnd = errors.New("drain turn budget reached")
var errScanSlice = errors.New("candidate scan paused; remaining requests saved")

func (d *drainer) scanPath() string { return filepath.Join(d.paths.Drain, "scan-tail.v1") }

func (d *drainer) readScan() error {
	f, err := openPrivateFile(d.scanPath(), os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxScanBytes+1))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if len(data) > maxScanBytes || len(data) == 0 || data[len(data)-1] != '\n' {
		return errors.New("invalid scan tail size or terminator")
	}
	d.scanTail = make(map[string]bool)
	for id := range strings.SplitSeq(string(data[:len(data)-1]), "\n") {
		if !ValidRequestID(id) || d.scanTail[id] {
			return errors.New("invalid scan tail request ID")
		}
		d.scanTail[id] = true
	}
	return nil
}

// Commit only at a safe candidate boundary. A crash before rename can
// replay selection, but the store remains authoritative for every claim.
func (d *drainer) saveScan(rows []QueueRequestRecord) error {
	var b strings.Builder
	for _, r := range rows {
		if d.resuming && !d.scanTail[r.ID] {
			continue // opportunistic light work is not part of the checkpoint
		}
		if !ValidRequestID(r.ID) || b.Len()+len(r.ID)+1 > maxScanBytes {
			return errors.New("invalid or oversized scan tail")
		}
		b.WriteString(r.ID)
		b.WriteByte('\n')
	}
	if b.Len() == 0 {
		return d.clearScan()
	}
	f, err := os.CreateTemp(d.paths.Drain, ".scan-tail-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err = f.WriteString(b.String()); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(name, d.scanPath())
}

func (d *drainer) clearScan() error {
	if d.scanTail == nil {
		return nil
	}
	if err := os.Remove(d.scanPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	d.scanTail = nil
	return nil
}

// Keep the live order within the outstanding part of the sweep. No new
// submissions can keep that part growing. If it vanished, use the full turn.
func (d *drainer) remainingScan(pending []QueueRequestRecord) []QueueRequestRecord {
	d.scanOmitted, d.resuming = false, false
	if d.scanTail == nil {
		return pending
	}
	var tail []QueueRequestRecord
	for _, r := range pending {
		if d.scanTail[r.ID] {
			d.resuming = true
		} else if r.EffectiveEstimate().Class != "light" {
			continue
		}
		tail = append(tail, r)
	}
	if !d.resuming {
		return pending
	}
	d.scanOmitted = len(tail) < len(pending)
	return tail
}

func (d *drainer) pauseScan(rows []QueueRequestRecord) DrainDocument {
	if err := d.saveScan(rows); err != nil {
		return d.stop(DrainStoreError, fmt.Errorf("save scan tail: %w", err))
	}
	return d.stop(DrainDeferred, errScanSlice)
}
