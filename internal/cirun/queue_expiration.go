package cirun

import (
	"fmt"
	"os"
	"time"
)

const focusHoldReason = "heavy work is held in the focus window"

// A focus hold precedes any claim. Keep review and supersession stricter.
func (r QueueRequestRecord) eligibleForExpiry() bool {
	for _, attempt := range r.DrainAttempts {
		if attempt.Reason != focusHoldReason {
			return false
		}
	}
	r.DrainAttempts = nil // value receiver, preserve the audit trail in storage
	return r.unattempted() && r.LiveJoins != nil && *r.LiveJoins == 0
}

// expirePending serializes expiration against joins and claims under the same
// store lock. Older records have no opt-in and are always retained.
func (s RequestStore) expirePending(now time.Time) error {
	lock, err := s.lock(true)
	if err != nil {
		return err
	}
	defer releaseStoreLock(lock)
	records, err := s.readAll()
	if err != nil {
		return err
	}
	for _, r := range records {
		if r.QueueExpireAfter == "" || r.UID != os.Getuid() || !r.eligibleForExpiry() {
			continue
		}
		duration, err := time.ParseDuration(r.QueueExpireAfter)
		if err != nil || duration <= 0 || duration > 30*24*time.Hour {
			return storeError(fmt.Errorf("request %s: invalid queue_expire_after", r.ID))
		}
		if now.Before(r.RequestedAt.Add(duration)) {
			continue
		}
		r.State, r.Reason = RequestCancelled, "expired"
		r.CancelDetail = "pending feedback request exceeded queue_expire_after"
		r.FinishedAt = now.UTC()
		if err := s.writeRecord(r); err != nil {
			return err
		}
	}
	return nil
}
