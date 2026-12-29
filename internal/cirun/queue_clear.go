package cirun

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

var ErrClearPlanChanged = errors.New("queue clear plan changed")

var clearRepositoryID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ClearReport describes a pinned set of records and completed changes.
type ClearReport struct {
	Digest     string         `json:"digest"`
	Candidates []string       `json:"candidates"`
	Changed    []string       `json:"changed"`
	Excluded   map[string]int `json:"excluded"`
	States     map[string]int `json:"states"`
}

// ClearQueue previews or applies a scope bound to a plan digest. Pending
// cancels and retains requests; finished removes terminal requests; all
// removes both. The request-store lock protects selection and mutation.
func (s RequestStore) ClearQueue(now time.Time, scope, repositoryID, applyDigest string) (ClearReport, error) {
	out := ClearReport{Candidates: []string{}, Changed: []string{}, Excluded: map[string]int{}, States: map[string]int{}}
	if now.IsZero() || (scope != "pending" && scope != "finished" && scope != "all") {
		return out, errors.New("queue clear requires a nonzero time and scope pending, finished or all")
	}
	if repositoryID != "all" && !clearRepositoryID.MatchString(repositoryID) {
		return out, errors.New("queue clear requires repository ID or all")
	}
	if applyDigest != "" && !clearRepositoryID.MatchString(applyDigest) {
		return out, errors.New("queue clear requires a lowercase SHA-256 plan digest")
	}
	if s.Dir == "" {
		return out, storeError(errors.New("no request store directory"))
	}
	drain := drainPaths{Drain: filepath.Join(filepath.Dir(s.Dir), "drain")}
	if err := makeDrainDirs(drain); err != nil {
		return out, storeError(fmt.Errorf("queue clear drain directory: %w", err))
	}
	// Deletion must exclude a drain that still holds a snapshot of a record.
	// Pending cancellation retains the record. Like Cancel, it serializes
	// with markRunning on the store lock. If the drain publishes its pair
	// after our read, markRunning sees ErrRequestCancelled and the drain
	// releases its lease and worktree without executing the request.
	if scope != "pending" {
		drainLock, err := openOrCreatePrivate(filepath.Join(drain.Drain, "drain.lock"))
		if err != nil {
			return out, storeError(fmt.Errorf("queue clear drain lock: %w", err))
		}
		defer func() { _ = drainLock.Close() }()
		if err := tryLock(drainLock); err != nil {
			return out, storeError(fmt.Errorf("queue clear cannot lock active drain: %w", err))
		}
		defer func() { _ = unlock(drainLock) }()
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
	for _, rec := range records {
		// A retained tree may still have an uncertain live claim even when the
		// request record no longer holds one. Preserve it without guessing
		// whether its process is alive.
		claimed := false
		if rec.CommonDir != "" {
			pair, err := drain.dirs().readPair(drainTreeHash(rec.CommonDir))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				return out, storeError(fmt.Errorf("queue clear read claim for %s: %w", rec.ID, err))
			}
			claimed = err == nil && pair.RequestID == rec.ID && pair.ClaimID != ""
		}
		switch {
		case rec.UID != os.Getuid():
			out.Excluded["other_owner"]++
		case repositoryID != "all" && rec.LocalCloneID() != repositoryID:
			out.Excluded["other_repository"]++
		case claimed || rec.LeaseClaim != "" || rec.State == RequestRunning:
			out.Excluded["active"]++
		case rec.State == RequestPending && (scope == "pending" || scope == "all"):
			eligible = append(eligible, rec)
		case clearTerminal(rec.State) && (scope == "finished" || scope == "all"):
			eligible = append(eligible, rec)
		case rec.State == RequestPending || clearTerminal(rec.State):
			out.Excluded["outside_scope"]++
		default:
			out.Excluded["unknown_state"]++
		}
	}
	sort.Slice(eligible, func(i, j int) bool { return eligible[i].ID < eligible[j].ID })
	for _, rec := range eligible {
		out.Candidates = append(out.Candidates, rec.ID)
		out.States[rec.State]++
	}
	data, err := json.Marshal(struct {
		Version      int                  `json:"version"`
		Scope        string               `json:"scope"`
		RepositoryID string               `json:"repository_id"`
		Records      []QueueRequestRecord `json:"records"`
	}{1, scope, repositoryID, eligible})
	if err != nil {
		return out, storeError(err)
	}
	sum := sha256.Sum256(data)
	out.Digest = hex.EncodeToString(sum[:])
	if applyDigest == "" {
		return out, nil
	}
	if applyDigest != out.Digest {
		return out, ErrClearPlanChanged
	}
	for _, rec := range eligible {
		if scope == "pending" {
			rec.State, rec.Reason = RequestCancelled, "cancelled_by_owner"
			rec.CancelDetail = "queue clear plan " + out.Digest
			rec.FinishedAt = now.UTC()
			err = s.writeRecord(rec)
		} else {
			err = s.removeQueueRecord(rec.ID)
		}
		if err != nil {
			return out, fmt.Errorf("queue clear after %d completed changes, request %s: %w", len(out.Changed), rec.ID, err)
		}
		out.Changed = append(out.Changed, rec.ID)
	}
	return out, nil
}

func clearTerminal(state string) bool {
	switch state {
	case RequestPass, RequestFail, RequestUnknown, RequestSkipped, RequestCancelled:
		return true
	default:
		return false
	}
}
