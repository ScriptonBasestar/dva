package cirun

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// Slots outlive queue retention. An absent queue record behind a slot is
// ambiguous, including a crash between the durable binding and queue rename.
type executorAttempt struct {
	slot, identity, input, retry, attempt, contract string
	fence                                           int64
}

func newExecutorAttempt(c executorConfig, m, input executorObject) executorAttempt {
	fence, _ := m["fence"].(int64)
	key := strField(m, "idempotency_key")
	attempt := strField(m, "attempt_id")
	retry := strField(input, "rerun_of")
	return executorAttempt{
		slot:     "executor-key-" + executorDigest(c.Target, key),
		attempt:  "executor-attempt-" + executorDigest(c.Target, attempt),
		identity: executorDigest(c.revision(), key, strField(m, "execution_id"), attempt, strField(m, "correlation_id"), strconv.FormatInt(fence, 10)),
		input:    executorDigest(strField(input, "head"), strField(input, "base"), retry),
		retry:    retry, fence: fence,
	}
}

func (s RequestStore) executorFile(name string) (string, error) {
	f, err := openPrivateFile(filepath.Join(s.Dir, name), os.O_RDONLY)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil || len(b) > 1024 {
		return "", errExecutorMessage
	}
	return string(b), nil
}

func (a executorAttempt) lookup(s RequestStore, handle string) (QueueRequestRecord, string) {
	lock, err := s.lock(false)
	if err != nil {
		return QueueRequestRecord{}, "unknown"
	}
	if lock == nil {
		return QueueRequestRecord{}, "not_found"
	}
	defer releaseStoreLock(lock)
	return a.lookupLocked(s, handle)
}

func (a executorAttempt) lookupLocked(s RequestStore, handle string) (QueueRequestRecord, string) {
	data, err := s.executorFile(a.slot)
	if errors.Is(err, fs.ErrNotExist) {
		return QueueRequestRecord{}, "not_found"
	}
	parts := strings.Split(data, " ")
	if err != nil || len(parts) != 5 || !ValidRequestID(parts[3]) {
		return QueueRequestRecord{}, "unknown"
	}
	if parts[0] != a.identity || handle != "" && parts[3] != handle || a.input != "" && parts[1] != a.input {
		return QueueRequestRecord{}, "conflict"
	}
	var binding string
	rec, err := s.readRecordBound(parts[3], &binding)
	if err != nil || rec.Key != parts[2] || rec.ID != parts[3] {
		return QueueRequestRecord{}, "unknown"
	}
	if (rec.State == RequestPass || rec.State == RequestFail) && !s.executorResult(rec, parts[4]) {
		return QueueRequestRecord{}, "unknown"
	}
	return rec, ""
}

func (s RequestStore) executorFailure(previous QueueRequestRecord, contract string) bool {
	lock, err := s.lock(false)
	if err != nil || lock == nil {
		return false
	}
	defer releaseStoreLock(lock)
	var binding string
	rec, err := s.readRecordBound(previous.ID, &binding)
	return err == nil && rec.Key == previous.Key && rec.State == RequestFail && s.executorResult(rec, contract)
}

// Caller holds the request lock. A state label alone cannot attest a run.
func (s RequestStore) executorResult(r QueueRequestRecord, contract string) bool {
	if !eligibleResult(r) || r.UID != os.Getuid() || r.UID != os.Geteuid() {
		return false
	}
	report, err := readResultReceipt(filepath.Join(filepath.Dir(s.Dir), "ci"), r.Receipt)
	if err != nil || !matchesResult(r, report) {
		return false
	}
	if report.Contract != contract {
		return false
	}
	if contract == "" {
		return true
	}
	// Optional profiles carry the same pinned full-scope receipt as required
	// entrypoints, but do not attest compliance with a required entrypoint.
	opts := Options{Contract: config.StandardCIContract, Entrypoint: r.Profile, Scope: "full"}
	if !matchesCIContractEvidence(report, opts) {
		return false
	}
	claimed := *report.Satisfied
	completeCIContractEvidence(&report)
	return claimed == *report.Satisfied && claimed == (r.State == RequestPass)
}

// submit rechecks identity, the resource generation and the failed predecessor
// inside the same critical section that implements native queue deduplication.
func (a executorAttempt) submit(ctx context.Context, s RequestStore, rec QueueRequestRecord, source QueueSubmission, authorize func() string) (QueueRequestRecord, string) {
	lock, err := s.lock(true)
	if err != nil {
		return QueueRequestRecord{}, "unknown"
	}
	defer releaseStoreLock(lock)
	if found, code := a.lookupLocked(s, ""); code != "not_found" {
		return found, code
	}
	if _, err := s.executorFile(a.attempt); !errors.Is(err, fs.ErrNotExist) {
		if err != nil {
			return QueueRequestRecord{}, "unknown"
		}
		return QueueRequestRecord{}, "conflict"
	}
	fenceName := "executor-fence-" + executorDigest(rec.CommonDir, rec.RelPath, rec.Profile)
	value, err := s.executorFile(fenceName)
	if err == nil {
		prev, err := strconv.ParseInt(value, 10, 64)
		if err != nil || prev < 1 {
			return QueueRequestRecord{}, "unknown"
		}
		if a.fence < prev {
			return QueueRequestRecord{}, "stale_fence"
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return QueueRequestRecord{}, "unknown"
	}
	records, err := s.readAll()
	if err != nil {
		return QueueRequestRecord{}, "unknown"
	}
	if a.retry != "" {
		var last QueueRequestRecord
		for _, r := range records {
			if r.Key == rec.Key {
				last = r
			}
		}
		if last.ID != a.retry || last.State != RequestFail || !s.executorResult(last, a.contract) {
			return QueueRequestRecord{}, "conflict"
		}
	}
	var refusal string
	result, err := s.submitLocked(records, rec, a.retry != "", source, nil, func(id string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if refusal = authorize(); refusal != "" {
			return errExecutorMessage
		}
		if err := s.writePrivate(fenceName, []byte(strconv.FormatInt(a.fence, 10))); err != nil {
			return err
		}
		if err := s.writePrivate(a.attempt, []byte(a.identity)); err != nil {
			return err
		}
		return s.writePrivate(a.slot, []byte(strings.Join([]string{a.identity, a.input, rec.Key, id, a.contract}, " ")))
	})
	if refusal != "" {
		return QueueRequestRecord{}, refusal
	}
	if err != nil {
		return QueueRequestRecord{}, "unknown"
	}
	if result.RerunLimit {
		return QueueRequestRecord{}, "conflict"
	}
	return result.Record, ""
}
