package cirun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"
)

// ErrPrunePlanChanged means that no records were changed because the plan
// no longer describes the eligible requests.
var ErrPrunePlanChanged = errors.New("queue prune plan changed")

// PruneReport identifies the planned requests and records completed writes.
// Cancelled can be nonempty when an apply encounters a store error.
type PruneReport struct {
	Digest           string         `json:"digest"`
	Candidates       []string       `json:"candidates"`
	Excluded         map[string]int `json:"excluded"`
	RetentionDetails map[string]int `json:"retention_details,omitempty"`
	Cancelled        []string       `json:"cancelled"`
}

// pruneBlocker omits the operator's age threshold, which is plan-specific.
func (r QueueRequestRecord) pruneBlocker() string {
	if r.UID != os.Getuid() {
		return "different_owner"
	}
	if r.QueuePurpose != "optional" {
		return "protected_or_unknown_purpose"
	}
	return r.retentionReason()
}

// Prune plans or applies cancellation of explicitly optional old requests.
// An empty applyDigest only reads the store. On apply the entire candidate
// set and its records are rechecked under the same lock used for the writes.
func (s RequestStore) Prune(now time.Time, olderThan time.Duration, applyDigest string) (PruneReport, error) {
	out := PruneReport{Candidates: []string{}, Excluded: map[string]int{}, Cancelled: []string{}}
	if olderThan < 24*time.Hour || now.IsZero() {
		return out, errors.New("queue prune requires a nonzero time and age of at least 24h")
	}
	lock, err := s.lock(applyDigest != "")
	if err != nil {
		return out, err
	}
	var records []QueueRequestRecord
	if lock != nil {
		defer releaseStoreLock(lock)
		records, err = s.readAll()
		if err != nil {
			return out, err
		}
	}
	var eligible []QueueRequestRecord
	for _, r := range records {
		if !r.Live() {
			continue
		}
		reason := r.pruneBlocker()
		switch reason {
		case "":
			if now.Before(r.RequestedAt.Add(olderThan)) {
				out.Excluded["younger_than_threshold"]++
				continue
			}
		case "different_owner", "protected_or_unknown_purpose":
			out.Excluded[reason]++
			continue
		default:
			// Preserve the aggregate for existing consumers.
			out.Excluded["joined_or_attempted"]++
			if out.RetentionDetails == nil {
				out.RetentionDetails = make(map[string]int)
			}
			out.RetentionDetails[reason]++
			continue
		}
		eligible = append(eligible, r)
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].ID < eligible[j].ID })
	for _, r := range eligible {
		out.Candidates = append(out.Candidates, r.ID)
	}
	// The full record pins identity, binding and mutable execution state.
	// The timestamp is deliberately omitted so a plan stays usable as time
	// passes only while the eligible set itself remains unchanged.
	input, err := json.Marshal(struct {
		Version int                  `json:"version"`
		Age     int64                `json:"age_ns"`
		Records []QueueRequestRecord `json:"records"`
	}{1, int64(olderThan), eligible})
	if err != nil {
		return out, storeError(err)
	}
	digest := sha256.Sum256(input)
	out.Digest = hex.EncodeToString(digest[:])
	if applyDigest == "" {
		return out, nil
	}
	if applyDigest != out.Digest {
		return out, ErrPrunePlanChanged
	}
	for _, rec := range eligible {
		rec.State, rec.Reason = RequestCancelled, "cancelled_by_owner"
		rec.CancelDetail = "queue prune plan " + out.Digest
		rec.FinishedAt = now.UTC()
		if err := s.writeRecord(rec); err != nil {
			return out, fmt.Errorf("queue prune after %d cancellations: %w", len(out.Cancelled), err)
		}
		out.Cancelled = append(out.Cancelled, rec.ID)
	}
	return out, nil
}
