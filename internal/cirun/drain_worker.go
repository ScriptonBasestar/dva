package cirun

import (
	"errors"
	"os"
	"time"
)

var errWorkerChanged = errors.New("worker_changed: executable replaced or unavailable; defer new work to the next drain")

// Installation replaces the executable atomically. Compare file identities,
// not revision ordering: rollbacks and same-version rebuilds count too.
type workerImage struct {
	path    string
	initial os.FileInfo
}

func watchWorker(path string) *workerImage {
	info, _ := os.Stat(path)
	return &workerImage{path: path, initial: info}
}

func (d *drainer) yieldReason() error {
	if !d.opts.YieldAt.IsZero() && !queueNow().Before(d.opts.YieldAt) {
		return errDrainYield
	}
	if w := d.opts.worker; w != nil {
		info, err := os.Stat(w.path)
		if err != nil || w.initial == nil || !os.SameFile(w.initial, info) {
			return errWorkerChanged
		}
	}
	return nil
}

// RequestStore publishes records by rename. Directory metadata is a wakeup
// hint only: always re-read under the store lock before making a decision.
// Bound missed notifications on coarse filesystems and time-only transitions.
const queueRescan = 15 * time.Second

type arrivalWatch struct {
	stamp time.Time
	next  time.Time
}

func (w *arrivalWatch) due(dir string, now time.Time) bool {
	info, err := os.Lstat(dir)
	changed := false
	if err == nil && info.IsDir() {
		changed = !info.ModTime().Equal(w.stamp)
		w.stamp = info.ModTime()
	}
	if !changed && now.Before(w.next) {
		return false
	}
	w.next = now.Add(queueRescan)
	return true
}
