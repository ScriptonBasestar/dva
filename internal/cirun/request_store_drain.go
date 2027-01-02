package cirun

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"
)

// Drain reasons recorded on a request (dva TASK-639, TASK-640). What each run
// outcome does to the request (TASK-640 «결과 대응») is drainer.runResult and
// the reverts in drain_candidate.go.
const (
	ReasonDrainLost          = "drain_lost"
	ReasonJoined             = "joined"
	ReasonFlightBusy         = "flight_busy"
	ReasonWorktreeRetained   = "worktree_retained"
	ReasonWorktreeAddFailed  = "worktree_add_failed"
	ReasonSparseCheckout     = "sparse_checkout"
	ReasonSubmodules         = "submodules"
	ReasonEnvFileDrift       = "env_file_drift"
	ReasonConfigDrift        = "config_drift"
	ReasonUnreachable        = "unreachable"
	ReasonQuarantineBlocked  = "quarantine_blocked"
	ReasonContended          = "contended"
	ReasonSignaled           = "signaled"
	ReasonExceedsWindow      = "exceeds_window"
	ReasonCleanupUnconfirmed = "cleanup_unconfirmed"
	// ReasonWindowBoundary holds a heavy request whose admission wait and
	// run cannot end by the next focus start, and records a heavy run the
	// watchdog cut there.
	ReasonWindowBoundary = "window_boundary"
	// ReasonLaunchFailed is a failed receipt whose failing steps all failed
	// before their process started.
	ReasonLaunchFailed = "launch_failed"
)

// maxDrainAttemptLines bounds a request's drain attempt log («drain 한 번» 4.3).
const maxDrainAttemptLines = 20

// maxDrainAttemptDetail bounds one attempt line's Detail, so an error text
// cannot grow a record without limit.
const maxDrainAttemptDetail = 512

// boundDetail cuts detail to maxDrainAttemptDetail bytes on a rune boundary.
func boundDetail(detail string) string {
	if len(detail) <= maxDrainAttemptDetail {
		return detail
	}
	cut := maxDrainAttemptDetail
	for cut > 0 && !utf8.RuneStart(detail[cut]) {
		cut--
	}
	return detail[:cut]
}

// recordDecision appends one drain decision. A decision with the same reason
// and preclaim hold as the last line updates its time, count and detail instead,
// so a request held for hours keeps one line; the log keeps the latest 20 lines.
func (r *QueueRequestRecord) recordDecision(at time.Time, reason, detail string, env map[string]string, hold string) {
	detail = boundDetail(detail)
	if n := len(r.DrainAttempts); n > 0 && r.DrainAttempts[n-1].Reason == reason && r.DrainAttempts[n-1].PreclaimHold == hold {
		last := &r.DrainAttempts[n-1]
		// Older coalesced records have already lost their first observation.
		// Do not estimate it from the latest decision or from submission time.
		if last.Count <= 1 {
			last.FirstAt = last.At
		}
		if at.Before(last.At) {
			last.FirstAt = time.Time{}
		}
		last.At = at
		last.Count = max(last.Count, 1) + 1
		last.Detail = detail
		if env != nil {
			last.Env = maps.Clone(env)
		}
		return
	}
	r.DrainAttempts = append(r.DrainAttempts, DrainAttempt{At: at, Reason: reason, Detail: detail, Env: maps.Clone(env), PreclaimHold: hold})
	if extra := len(r.DrainAttempts) - maxDrainAttemptLines; extra > 0 {
		r.DrainAttempts = append([]DrainAttempt(nil), r.DrainAttempts[extra:]...)
	}
}

// update changes one record under the exclusive store lock: one state change,
// no other lock taken meanwhile. A record missing under the lock is a store
// error, because the drain only changes records it has just read.
func (s RequestStore) update(id string, change func(*QueueRequestRecord) error) (QueueRequestRecord, error) {
	lock, err := s.lock(true)
	if err != nil {
		return QueueRequestRecord{}, err
	}
	defer releaseStoreLock(lock)
	rec, err := s.readRecord(id)
	if errors.Is(err, ErrUnknownRequest) {
		return QueueRequestRecord{}, recordError(filepath.Join(s.Dir, id+".json"), errors.New("removed while the drain held the request"))
	}
	if err != nil {
		return QueueRequestRecord{}, err
	}
	if rec.State == RequestCancelled {
		return QueueRequestRecord{}, ErrRequestCancelled
	}
	if err := change(&rec); err != nil {
		return QueueRequestRecord{}, err
	}
	if err := s.writeRecord(rec); err != nil {
		return QueueRequestRecord{}, err
	}
	return rec, nil
}

// drainNote is what a drain decision carries besides its reason: the head
// config values of 4.2 («class·코어 수·입장 대기·실행 제한은 요청과 head 마다
// 레코드에 남긴다») and HOME, PATH and XDG_CONFIG_HOME of the drain that read
// them. Both are empty before the candidate's config was read.
type drainNote struct {
	prior        *Report // same receipt snapshot for both disk checks, independent of reuse
	inputs       *QueueInputs
	preclaimHold string
	Estimate     *RequestEstimate
	Env          map[string]string
	// Detail is the attempt line's Detail.
	Detail string
	// Mode is the attempt line's Mode: the window the watchdog read when it
	// cut a heavy run.
	Mode string
}

func (n drainNote) apply(r *QueueRequestRecord, at time.Time, reason string) {
	if n.Estimate != nil {
		est := *n.Estimate
		r.DrainEstimate = &est
	}
	r.recordDecision(at, reason, n.Detail, n.Env, n.preclaimHold)
	r.DrainAttempts[len(r.DrainAttempts)-1].Mode = n.Mode
	if n.inputs != nil {
		r.DrainAttempts[len(r.DrainAttempts)-1].SiblingCommits = maps.Clone(n.inputs.Siblings)
	}
}

// noteAttempt records a drain decision that leaves the request pending.
func (s RequestStore) noteAttempt(id, reason string, note drainNote, at time.Time) error {
	_, err := s.update(id, func(r *QueueRequestRecord) error {
		note.apply(r, at, reason)
		return nil
	})
	return err
}

// noteUnclaimed records a failed admission only while the request is still
// pending. The state check and write share the store lock so an old snapshot
// cannot overwrite a request claimed or completed in the meantime.
func (s RequestStore) noteUnclaimed(id, reason string, note drainNote, at time.Time) error {
	_, err := s.update(id, func(r *QueueRequestRecord) error {
		if r.State != RequestPending {
			return storeError(fmt.Errorf("request %s is %s, not pending", id, r.State))
		}
		note.apply(r, at, reason)
		return nil
	})
	return err
}

// markRunning takes a pending request out of the queue with the lease claim of
// this attempt.
func (s RequestStore) markRunning(id, claim string, note drainNote, at time.Time) (QueueRequestRecord, error) {
	return s.update(id, func(r *QueueRequestRecord) error {
		if r.State != RequestPending {
			return storeError(fmt.Errorf("request %s is %s, not pending", id, r.State))
		}
		r.State, r.LeaseClaim, r.Reason = RequestRunning, claim, ""
		if r.LiveJoins != nil && r.FirstClaimedAt.IsZero() {
			r.FirstClaimedAt = at
		}
		note.apply(r, at, RequestRunning)
		r.DrainAttempts[len(r.DrainAttempts)-1].Worker = currentQueueWorker(r.Attempts + 1)
		return nil
	})
}

// revertPending returns a request the drain took out without a result: the
// attempt count stays.
func (s RequestStore) revertPending(id, reason string, note drainNote, at time.Time) error {
	_, err := s.update(id, func(r *QueueRequestRecord) error {
		r.State, r.LeaseClaim, r.YieldTo, r.Yielding = RequestPending, "", "", false
		note.apply(r, at, reason)
		return nil
	})
	return err
}

// drainResult is one outcome the drain records on a request.
type drainResult struct {
	InputDrift   bool
	TimeoutSteps string
	JUnit        *QueueJUnitEvidence
	State        string
	Reason       string
	Receipt      string
	// Counted adds the outcome to the attempt count.
	Counted bool
	Note    drainNote
}

// Stop only when a new input-drift receipt follows a counted stale receipt.
// Match RetryQueuedAt, not the last line: holds and the new claim may intervene.
// Older executors did not identify the first stale cause. Missing history
// or a reused receipt must retain the normal retry budget.
func repeatedDrift(r *QueueRequestRecord, res drainResult) bool {
	if !res.Counted || !res.InputDrift || res.State != RequestUnknown || res.Reason != "stale" ||
		r.Attempts == 0 || r.RetryQueuedAt.IsZero() || r.Receipt == "" || res.Receipt == "" || res.Receipt == r.Receipt {
		return false
	}
	for _, a := range r.DrainAttempts {
		if a.At.Equal(r.RetryQueuedAt) && a.Reason == "stale" {
			return true
		}
	}
	return false
}

// recordResult records a result. An unknown result under max_attempts
// returns the request to pending with the same ID («`unknown` 과 시도 횟수»);
// repeated input drift, optional timeouts and unknowns at the limit are finished.
func (s RequestStore) recordResult(id string, res drainResult, maxAttempts int, at time.Time) (QueueRequestRecord, error) {
	return s.update(id, func(r *QueueRequestRecord) error {
		// An explicit replay may have bound this pending request after the
		// drain took its snapshot. Leave it pending for a dedicated attempt.
		if res.Reason == ReasonJoined && r.needsBoundReceipt() {
			return nil
		}
		applyResult(r, res, maxAttempts, at)
		return nil
	})
}

func applyResult(r *QueueRequestRecord, res drainResult, maxAttempts int, at time.Time) {
	r.YieldTo, r.Yielding = "", false
	drift := repeatedDrift(r, res)
	repeated := false
	if res.Counted {
		previous := r.TimeoutSteps
		r.TimeoutSteps = ""
		if r.QueuePurpose == "optional" && !r.Fresh && r.LiveJoins != nil && *r.LiveJoins == 0 &&
			res.State == RequestUnknown && res.Reason == "timed_out" && res.Receipt != "" && res.TimeoutSteps != "" {
			r.TimeoutSteps = res.TimeoutSteps
			repeated = r.Attempts > 0 && previous == r.TimeoutSteps
		}
		r.Attempts++
	}
	if res.State == RequestCancelled && res.Reason == "superseded" {
		r.SupersededBy = r.InterruptBy
	}
	r.RetryReason = ""
	r.LeaseClaim, r.Reason, r.Receipt = "", res.Reason, res.Receipt
	r.JUnit = res.JUnit
	r.State = res.State
	if repeated {
		res.Note.Detail = "retry stopped: repeated optional timeout; " + res.Note.Detail
	}
	if drift {
		res.Note.Detail = "retry stopped: input drift after prior stale receipt; inspect source inputs before resubmission"
	}
	if r.State == RequestUnknown && r.Attempts < maxAttempts-r.InheritedAttempts && !repeated && !drift && r.InterruptBy == "" {
		r.State = RequestPending
		if res.Counted {
			r.RetryQueuedAt, r.RetryReason = at, res.Reason
		}
	}
	if !r.Live() {
		r.FinishedAt = at
	}
	res.Note.apply(r, at, res.Reason)
}

// recoverLost is «drain 한 번» 3's first rule: a request still running from an
// earlier drain is unknown with reason drain_lost, counted, and pending again
// below max_attempts. With apply false nothing is written and the result is
// what a real drain would record.
func (s RequestStore) recoverLost(maxAttempts int, at time.Time, apply bool) ([]QueueRequestRecord, error) {
	lock, err := s.lock(apply)
	if err != nil || lock == nil {
		return nil, err
	}
	defer releaseStoreLock(lock)
	records, err := s.readAll()
	if err != nil {
		return nil, err
	}
	var lost []QueueRequestRecord
	for _, r := range records {
		if r.State != RequestRunning {
			continue
		}
		limit := maxAttempts
		if r.InterruptBy != "" {
			limit = 0
		}
		applyResult(&r, drainResult{State: RequestUnknown, Reason: ReasonDrainLost, Counted: true}, limit, at)
		if apply {
			if err := s.writeRecord(r); err != nil {
				return lost, err
			}
		}
		lost = append(lost, r)
	}
	return lost, nil
}

// purgeFinished removes finished records whose retention has passed since
// FinishedAt (RequestedAt for a record without one). Pair files under
// drain/worktrees are not records and stay. With apply false it only counts.
func (s RequestStore) purgeFinished(retention time.Duration, now time.Time, apply bool) (int, error) {
	lock, err := s.lock(apply)
	if err != nil || lock == nil {
		return 0, err
	}
	defer releaseStoreLock(lock)
	records, err := s.readAll()
	if err != nil {
		return 0, err
	}
	keep := retainSuccessors(records, now.Add(-retention))
	purged := 0
	for _, r := range records {
		if keep[r.ID] {
			continue
		}
		if apply {
			if err := s.removeQueueRecord(r.ID); err != nil {
				return purged, err
			}
		}
		purged++
	}
	return purged, nil
}

// removeQueueRecord must be called with the request-store exclusive lock held.
// If record removal fails after evidence removal, the error identifies the
// partial operation. CI receipts are stored elsewhere and are not removed.
func (s RequestStore) removeQueueRecord(id string) error {
	if err := os.Remove(filepath.Join(s.Dir, id+".junit.zip")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return storeError(fmt.Errorf("remove request %s JUnit: %w", id, err))
	}
	if err := os.Remove(filepath.Join(s.Dir, id+".json")); err != nil {
		return storeError(fmt.Errorf("remove request %s record after JUnit removal: %w", id, err))
	}
	return nil
}
