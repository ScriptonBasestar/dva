package cirun

import (
	"fmt"
	"os"
	"time"
)

const focusHoldReason = "heavy work is held in the focus window"

// A focus hold precedes any claim. Ordinary branch review remains stricter.
func (r QueueRequestRecord) unjoinedBeforeClaim() bool {
	for _, attempt := range r.DrainAttempts {
		if attempt.Reason != focusHoldReason {
			return false
		}
	}
	r.DrainAttempts = nil // value receiver, preserve the audit trail in storage
	return r.unattempted() && r.LiveJoins != nil && *r.LiveJoins == 0
}

// drainSnapshot expires eligible requests and returns the resulting records
// from one locked read. Include terminal records for repository turn ordering.
// Claims still recheck state under the store lock before starting work.
func (s RequestStore) drainSnapshot(now time.Time) ([]QueueRequestRecord, error) {
	lock, err := s.lock(true)
	if err != nil {
		return nil, err
	}
	defer releaseStoreLock(lock)
	records, err := s.readAll()
	if err != nil {
		return nil, err
	}
	for i, r := range records {
		if r.protected() || r.QueueExpireAfter == "" || r.UID != os.Getuid() || !r.unjoinedBeforeClaim() {
			continue
		}
		duration, err := time.ParseDuration(r.QueueExpireAfter)
		if err != nil || duration <= 0 || duration > 30*24*time.Hour {
			return nil, storeError(fmt.Errorf("request %s: invalid queue_expire_after", r.ID))
		}
		if now.Before(r.RequestedAt.Add(duration)) {
			continue
		}
		r.State, r.Reason = RequestCancelled, "expired"
		r.CancelDetail = "pending feedback request exceeded queue_expire_after"
		r.FinishedAt = now.UTC()
		if err := s.writeRecord(r); err != nil {
			return nil, err
		}
		records[i] = r
	}
	return records, nil
}
