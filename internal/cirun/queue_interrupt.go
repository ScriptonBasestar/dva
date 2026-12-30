package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"time"
)

var errInterruptCheck = errors.New("queue interrupt check failed")
var errSupersededRunning = errors.New("running request superseded")

// SupersedeRunning requests cooperative interruption of eligible running ancestors.
// A drain retains the lease until the run and its cleanup have returned.
func (s RequestStore) SupersedeRunning(ctx context.Context, keepID string) (int, error) {
	next, err := s.Get(keepID)
	if err != nil {
		return 0, err
	}
	if next.UID != os.Getuid() || next.State != RequestPending || next.QueuePurpose != "optional" || !next.replacementEnabled() || next.LiveJoins == nil || *next.LiveJoins != 0 {
		return 0, fmt.Errorf("%w: replacement must be an unshared optional pending request", ErrRequestNotCancellable)
	}
	all, err := s.List(false)
	if err != nil {
		return 0, err
	}
	var proven []QueueRequestRecord
	for _, old := range all {
		// An interruption leaves an InterruptBy marker that cannot serve
		// as a replayable intermediate link for inherited checks.
		if old.CoverageBaseBound {
			continue
		}
		if old.State == RequestRunning && old.UID == next.UID && old.QueuePurpose == "optional" && old.LiveJoins != nil && *old.LiveJoins == 0 && old.LeaseClaim != "" && old.InterruptBy == "" && old.sameReplacementScope(next) && old.RequestedAt.Before(next.RequestedAt) && old.Head != next.Head && equalEnvStates(old.EnvFiles, next.EnvFiles) && queueAncestry(ctx, &old, next.Head) == "ancestor" {
			proven = append(proven, old)
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	lock, err := s.lock(true)
	if err != nil {
		return 0, err
	}
	defer releaseStoreLock(lock)
	current, err := s.readRecord(keepID)
	if err != nil {
		return 0, err
	}
	if !reflect.DeepEqual(current, next) {
		return 0, fmt.Errorf("replacement changed")
	}
	count := 0
	for _, old := range proven {
		current, err := s.readRecord(old.ID)
		if err != nil {
			return count, err
		}
		if !reflect.DeepEqual(current, old) {
			continue
		}
		current.InterruptBy = keepID
		if err := s.writeRecord(current); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func watchQueueInterrupt(ctx context.Context, store RequestStore, id, claim string) (context.Context, func()) {
	runCtx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				r, err := store.Get(id)
				if err != nil {
					cancel(fmt.Errorf("%w: %w", errInterruptCheck, err))
					return
				}
				if r.State != RequestRunning || r.LeaseClaim != claim {
					cancel(fmt.Errorf("%w: queue claim changed", errInterruptCheck))
					return
				}
				if r.InterruptBy != "" {
					cancel(errSupersededRunning)
					return
				}
			}
		}
	}()
	return runCtx, func() { cancel(nil); <-done }
}
