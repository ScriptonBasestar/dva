package resourceadmission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// CheckLightStage verifies an exclusive queue reservation before a synchronous
// stage switch. The caller must have stopped dispatch and joined all workers.
// No capacity is released or added. Even a waiter prevents borrowing a turn.
func (l *Lease) CheckLightStage(ctx context.Context, p Policy, digest string, cores int) error {
	if err := CheckQueueShare(p, "light", cores); err != nil {
		return err
	}
	busy := errors.New("exclusive heavy reservation unavailable for a light stage")
	if l == nil || l.lock == nil || p.Weights["heavy"] < p.Weights["light"] {
		return busy
	}
	return locked(ctx, filepath.Join(l.dir, "state.lock"), func() error {
		entries, err := readEntriesContext(ctx, l.dir)
		if err != nil {
			return err
		}
		if len(entries) != 1 {
			return busy
		}
		e := entries[0]
		if e.ID != l.id || e.State != "running" || e.SupervisorPID != os.Getpid() || e.Policy != digest || e.Class != "heavy" || e.Pool != QueuePool || e.Priority != "background" || e.Cores < cores || e.Launching != 0 {
			return busy
		}
		for _, pgid := range e.PGIDs {
			if pgid <= 0 || !processGroupGone(pgid) {
				return busy
			}
		}
		return nil
	})
}
