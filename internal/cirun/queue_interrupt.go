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
		if old.State == RequestRunning && old.UID == next.UID && old.QueuePurpose == "optional" && old.LiveJoins != nil && *old.LiveJoins == 0 && old.LeaseClaim != "" && old.InterruptBy == "" && old.YieldTo == "" && old.sameReplacementScope(next) && old.RequestedAt.Before(next.RequestedAt) && old.Head != next.Head && equalEnvStates(old.EnvFiles, next.EnvFiles) && queueAncestry(ctx, &old, next.Head) == "ancestor" {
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
				if r.YieldTo != "" && store.beginYield(id, claim, cancel) {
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

var errUrgentYield = errors.New("deferred for urgent request")

func urgentPending(r QueueRequestRecord) bool {
	return r.UID == os.Getuid() && r.State == RequestPending && r.QueuePriority == "urgent" &&
		r.PrioritySource == "request" && r.Executor == "" && r.FederationScope == ""
}

func canYield(r QueueRequestRecord) bool {
	return r.UID == os.Getuid() && r.State == RequestRunning && r.LeaseClaim != "" &&
		r.QueuePurpose == "optional" && r.QueuePriority != "urgent" && !r.Fresh && !r.StagedInput &&
		!r.CoverageBaseBound && r.Executor == "" && r.FederationScope == "" && r.QueuePolicy != "all" &&
		len(r.Submissions) == 1 && r.SubmissionsDropped == 0 && r.InterruptBy == "" && r.replacementEnabled() && r.LiveJoins != nil && *r.LiveJoins == 0
}

// OfferUrgentYield asks outside the lock, then checks both records under the
// writer lock. Never transfer evidence or supersede the interrupted job.
func (s RequestStore) OfferUrgentYield(ctx context.Context, id string, confirm func(QueueRequestRecord) bool) error {
	next, err := s.Get(id)
	if err != nil || !urgentPending(next) {
		return err
	}
	rows, err := s.List(false)
	if err != nil {
		return err
	}
	for _, old := range rows {
		if !canYield(old) || old.YieldTo != "" || !confirm(old) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		_, err := s.update(old.ID, func(r *QueueRequestRecord) error {
			current, err := s.readRecord(id)
			if err != nil {
				return err
			}
			if urgentPending(current) && reflect.DeepEqual(*r, old) {
				r.YieldTo = id
			}
			return nil
		})
		return err
	}
	return nil
}

// Serialize the last eligibility check and cancellation with joins. Before
// this point a join wins. After it, joins wait for the running claim to end.
func (s RequestStore) beginYield(id, claim string, cancel context.CancelCauseFunc) bool {
	lock, err := s.lock(true)
	if err != nil {
		return false
	}
	defer releaseStoreLock(lock)
	r, err := s.readRecord(id)
	if err != nil || r.LeaseClaim != claim || !canYield(r) || r.Yielding || !ValidRequestID(r.YieldTo) {
		return false
	}
	next, err := s.readRecord(r.YieldTo)
	if err != nil || !urgentPending(next) {
		return false
	}
	r.Yielding = true
	if err := s.writeRecord(r); err != nil {
		return false
	}
	cancel(errUrgentYield)
	return true
}
