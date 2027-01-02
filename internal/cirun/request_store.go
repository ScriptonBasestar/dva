package cirun

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ScriptonBasestar/dva/internal/statedir"
)

// Queued request states (dva TASK-637). pending and running are live; the rest
// are finished results.
const (
	RequestPending   = "pending"
	RequestRunning   = "running"
	RequestPass      = "pass"
	RequestFail      = "fail"
	RequestUnknown   = "unknown"
	RequestSkipped   = "skipped"
	RequestCancelled = "cancelled"
)

var ErrRequestCancelled = errors.New("request is cancelled")
var ErrRequestNotCancellable = errors.New("request is not pending")

// requestRecordVersion is the layout version of a request record file.
const requestRecordVersion = 2

// maxRequestsPerKey bounds the records one key may have: the first request
// and one --rerun, so a deterministic failure uses at most two heavy runs.
const maxRequestsPerKey = 2

// maxRequestRecordBytes bounds one record read; a record is a few KiB.
const maxRequestRecordBytes = 1 << 20

// requestStoreLockWait is how long a store operation waits for requests/lock
// before it fails as a store error. A variable so tests can shorten it.
var requestStoreLockWait = 5 * time.Second

const requestStorePoll = 50 * time.Millisecond

// requestIDPattern is <UTC yyyymmddThhmmssZ>-<8 lower-case hex>.
var requestIDPattern = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)

// ValidRequestID reports whether id has the request ID form.
func ValidRequestID(id string) bool { return requestIDPattern.MatchString(id) }

// QueueRequestRecord is one asynchronous CI request (`dva ci --queue`). The
// drain (dva TASK-639) reads it to run the request; `dva ci queue list/show`
// read it to report. Root and Top are the first requester's. Submissions are
// bounded diagnostic observations and do not determine rescheduling rights.
type QueueRequestRecord struct {
	rangePlan          *landedRangePlan // Intake only, never stored.
	expandedCapacity   bool             // Local admission snapshot only. Never serialized or part of the execution key.
	StagedInput        bool             `json:"staged_input,omitempty"` // absent on legacy checkout-only requests
	StagedTree         string           `json:"staged_tree,omitempty"`
	StagedParent       string           `json:"staged_parent,omitempty"`
	CancelSession      string           `json:"cancel_session,omitempty"`
	ExpectedGeneration int64            `json:"expected_generation,omitempty"`
	Executor           string           `json:"executor,omitempty"`
	ExpectedKey        string           `json:"expected_verification_key,omitempty"`
	FederationScope    string           `json:"federation_scope,omitempty"`
	// Evidence required for successor success, including optional latest-pending.
	RequiredProfile  string `json:"required_profile_sha256,omitempty"`
	RequiredContract string `json:"required_contract,omitempty"`
	// MigratedProfile identifies the same profile with only the independence declaration added.
	MigratedProfile string `json:"migrated_profile,omitempty"`
	// HostRequiredPolicy is the device default bound at submission, only when the profile declares none.
	HostRequiredPolicy string              `json:"host_required_policy,omitempty"`
	BaseIndependent    bool                `json:"queue_base_independent,omitempty"`
	QueuePolicy        string              `json:"queue_policy,omitempty"`
	PrioritySource     string              `json:"queue_priority_source,omitempty"`
	QueuePriority      string              `json:"queue_priority,omitempty"`
	WeightedTurns      bool                `json:"weighted_turns,omitempty"`
	QueueDebounce      time.Duration       `json:"queue_debounce_ns,omitempty"`
	QueueMaxWait       time.Duration       `json:"queue_max_wait_ns,omitempty"`
	FirstQueuedAt      time.Time           `json:"first_queued_at,omitzero"`
	Yielding           bool                `json:"yielding,omitempty"`
	YieldTo            string              `json:"yield_to,omitempty"`
	InterruptBy        string              `json:"interrupt_by,omitempty"`
	Submissions        []QueueSubmission   `json:"submissions,omitempty"`
	SubmissionsDropped uint64              `json:"submissions_dropped,omitempty"`
	JUnit              *QueueJUnitEvidence `json:"junit,omitempty"`
	Version            int                 `json:"version"`
	ID                 string              `json:"request_id"`
	// Key is the RequestKey digest identical requests share.
	Key              string `json:"key"`
	Profile          string `json:"profile"`
	Subproject       string `json:"subproject,omitempty"`
	Fresh            bool   `json:"fresh"`
	QueueExpireAfter string `json:"queue_expire_after,omitempty"`
	QueueIntent
	// Root is the directory of the discovered config file, symlink-resolved.
	Root string `json:"root"`
	// Top is the symlink-resolved worktree top.
	Top string `json:"top"`
	// RelPath is Root relative to Top, slash-separated, "." for the top.
	RelPath string `json:"rel_path"`
	// CommonDir is the symlink-resolved absolute Git common directory.
	CommonDir string `json:"common_dir"`
	// Head is the full lower-case object name of the requested commit.
	Head         string    `json:"head"`
	Base         string    `json:"base,omitempty"`
	ObjectFormat string    `json:"object_format"`
	RequestedAt  time.Time `json:"requested_at"`
	// LiveJoins counts subsequent submissions folded into this live request.
	// Nil means observation did not start at intake (legacy record).
	LiveJoins      *uint64   `json:"live_joins,omitempty"`
	FirstClaimedAt time.Time `json:"first_claimed_at,omitzero"`
	// SupersedeBranch is the group whose opted-in requests may replace one
	// another: refs/heads/* for one worktree at that branch tip, or the
	// refs/remotes/origin/* ref of ci.queue_target for every worktree.
	SupersedeBranch string `json:"supersede_branch,omitempty"`
	// OriginalBranch preserves incoming links made before target promotion.
	OriginalBranch string `json:"original_branch,omitempty"`
	// PendingTarget is the declared tracking ref at branch intake. Never
	// infer it for older records from checkout names or submission metadata.
	PendingTarget string `json:"pending_target,omitempty"`
	// ReplacementOff is why intake put the request in no group. Records
	// written before this field have neither a group nor a reason.
	ReplacementOff string `json:"replacement_off_reason,omitempty"`
	// RetryQueuedAt records when a counted unknown result returned to pending.
	// Older records and requests without a retry use RequestedAt for ordering.
	RetryQueuedAt time.Time `json:"retry_queued_at,omitzero"`
	// Retain the counted retry cause across claims and diagnostic log rotation.
	RetryReason string `json:"retry_reason,omitempty"`
	UID         int    `json:"uid"`
	State       string `json:"state"`
	Attempts    int    `json:"attempts"`
	// InheritedAttempts counts the most spent predecessor budget. Keep it
	// separate from the attempt number bound to this request's receipts.
	InheritedAttempts int `json:"inherited_attempts,omitempty"`
	// Reason starts empty and markRunning clears it. A pre-step rollback
	// records its reason only in DrainAttempts. A counted retry retains
	// the last outcome (for example timed_out or drain_lost).
	Reason string `json:"reason,omitempty"`
	// TimeoutSteps pins the last counted optional deadline across drains.
	TimeoutSteps string `json:"timeout_steps_sha256,omitempty"`
	CancelDetail string `json:"cancel_detail,omitempty"`
	// CoverageBaseBound preserves the comparison base of inherited checks.
	CoverageBaseBound bool          `json:"coverage_base_bound,omitempty"`
	Coverage          *coverageEdge `json:"coverage,omitempty"`
	// A user retry changes only a pending record. A prior failure and its
	// original evidence stay immutable, so that link lives on the new request.
	UserRetryTo      string `json:"user_retry_to,omitempty"`
	ContinuesFailure string `json:"continues_failure,omitempty"`
	// ManualReplay requires an exact Git replay proof on every result lookup.
	ManualReplay bool `json:"manual_replay,omitempty"`
	// SupersededBy identifies the direct replacement, not evidence for this head.
	SupersededBy string `json:"superseded_by,omitempty"`
	// Receipt is the absolute path of the result's CI receipt.
	Receipt string `json:"receipt,omitempty"`
	// LeaseClaim is the resource lease claim ID of the current attempt.
	LeaseClaim string `json:"lease_claim,omitempty"`
	// ConfigPath is the config file relative to Top as discovered, its own
	// symlink not resolved: the drain reads the config inside its worktree.
	ConfigPath string `json:"config_path"`
	// KeyConfigPath is the config path the key holds: symlink-resolved,
	// relative to Top.
	KeyConfigPath string `json:"key_config_path"`
	// EnvFiles are the env_file declarations in declaration order.
	EnvFiles []RequestEnvFile `json:"env_files"`
	// Estimate is what the requester's working-copy config declared.
	Estimate RequestEstimate `json:"estimate"`
	// DrainEstimate is what the drain read from the head config (dva TASK-639
	// «drain 한 번» 4.2); it takes precedence over Estimate in the filter.
	DrainEstimate *RequestEstimate `json:"drain_estimate,omitempty"`
	DrainAttempts []DrainAttempt   `json:"drain_attempts"`
	// FinishedAt is when the request reached a finished state; retention
	// counts from it.
	FinishedAt time.Time `json:"finished_at,omitzero"`
}

// RequestEnvFile is one env_file declaration: the literal path L (absolute,
// symlinks not resolved) and the EnvFileState the key holds. Contents are never
// recorded, only their sha256.
type RequestEnvFile struct {
	Pinned   bool   `json:"pinned,omitempty"`
	Path     string `json:"path"`
	Location string `json:"location"`
	Present  bool   `json:"present"`
	Digest   string `json:"digest"`
}

// RequestEstimate is the request-time estimate of the profile's admission
// class, admission wait, execution limit and declared cores, read from the
// working-copy config. The drain uses it only to filter candidates; it re-reads
// the head config.
type RequestEstimate struct {
	Class       string `json:"class,omitempty"`
	WaitTimeout string `json:"wait_timeout,omitempty"`
	Timeout     string `json:"timeout,omitempty"`
	// Cores is admission.cores as declared, absent when the profile keeps
	// the class default (resourceadmission.QueueCores resolves it on the
	// drain's host).
	Cores int `json:"cores,omitempty"`
}

// DrainAttempt is one drain decision about the request.
type DrainAttempt struct {
	// FirstAt is known only for repeated decisions observed from their start.
	FirstAt        time.Time         `json:"first_at,omitzero"`
	SiblingCommits map[string]string `json:"sibling_commits,omitempty"`
	// Only scheduler decisions before a lease may set this. The watchdog
	// can also report window_boundary after execution has already started.
	PreclaimHold string       `json:"preclaim_hold,omitempty"`
	Worker       *QueueWorker `json:"worker,omitempty"`
	At           time.Time    `json:"at"`
	Reason       string       `json:"reason"`
	// Count is how many drain decisions in a row had Reason, absent for one.
	Count int `json:"count,omitempty"`
	// Detail is the error behind Reason when there is one, for example the
	// recovery receipt a retained tree could not be read through; at most
	// maxDrainAttemptDetail bytes.
	Detail string `json:"detail,omitempty"`
	// Mode is the window the drain's watchdog read on the wall clock when it
	// cut a heavy run at the next focus start (reason window_boundary).
	Mode string `json:"mode,omitempty"`
	// Env is HOME, PATH and XDG_CONFIG_HOME of the drain that read the head
	// config, which user-level config and ci-budgets.yml come from.
	Env map[string]string `json:"env,omitempty"`
}

// Live reports whether the request still waits for or holds a run.
func (r QueueRequestRecord) Live() bool {
	return r.State == RequestPending || r.State == RequestRunning
}

// LastDrainReason is the reason of the latest drain attempt, empty when none.
func (r QueueRequestRecord) LastDrainReason() string {
	if len(r.DrainAttempts) == 0 {
		return ""
	}
	return r.DrainAttempts[len(r.DrainAttempts)-1].Reason
}

// RequestStore is the host-wide request directory: <id>.json records and the
// lock file every read and write takes.
type RequestStore struct {
	Dir string
}

// HostRequestStore is statedir.HostRoot()/requests. HOME and XDG_STATE_HOME are
// not used: agent sessions write requests and a launchd drain reads them, and
// the two may see different values.
func HostRequestStore() (RequestStore, error) {
	root, err := statedir.HostRoot()
	if err != nil {
		return RequestStore{}, &RequestStoreError{Err: fmt.Errorf("resolve host state directory: %w", err)}
	}
	return RequestStore{Dir: filepath.Join(root, "requests")}, nil
}

// RequestStoreError is a request store failure: the lock was not taken in
// time, or a record could not be read or written. The CLI exits 5 with it.
type RequestStoreError struct {
	Err error
}

func (e *RequestStoreError) Error() string { return "request store: " + e.Err.Error() }
func (e *RequestStoreError) Unwrap() error { return e.Err }

// ErrUnknownRequest means no record has the requested ID.
var ErrUnknownRequest = errors.New("unknown request")

// RequestRecordError is one record file the store cannot accept: unreadable,
// not a current-user-owned 0600 regular file, malformed, or written by another
// record layout version. It is a store error (exit 5) that names the file, so
// the operator can recover that one file (docs/ci-queue-requests.md «레코드
// 복구»). The recovery hint depends on the cause: a record from a newer dva is
// kept and read by that dva, a mode-only fault is restored with chmod 600, and
// anything else is inspected and removed. The store keeps failing closed: it
// never skips or rewrites a record it cannot read.
type RequestRecordError struct {
	Path string
	Err  error
}

// errRecordNewer marks a record whose layout version is newer than this dva
// reads; the file is valid and must not be removed.
var errRecordNewer = errors.New("record version is newer than this dva reads")

// errRecordMode marks a current-user-owned regular file whose only fault is
// its mode bits.
var errRecordMode = errors.New("record mode is not 0600")

func (e *RequestRecordError) Error() string {
	var hint string
	switch {
	case errors.Is(e.Err, errRecordNewer):
		hint = "upgrade to the dva that wrote it; do not remove that file"
	case errors.Is(e.Err, errRecordMode):
		hint = fmt.Sprintf("restore its mode with chmod 600 %s", e.Path)
	default:
		hint = "inspect it and remove that file to recover"
	}
	return fmt.Sprintf("record %s: %v; %s (docs/ci-queue-requests.md)", e.Path, e.Err, hint)
}
func (e *RequestRecordError) Unwrap() error { return e.Err }

func recordError(path string, err error) error {
	return storeError(&RequestRecordError{Path: path, Err: err})
}

func storeError(err error) error {
	if _, ok := errors.AsType[*RequestStoreError](err); ok {
		return err
	}
	return &RequestStoreError{Err: err}
}

// Get reads one request by ID under the shared lock. A malformed ID, a missing
// store and a missing record are ErrUnknownRequest; nothing is created.
func (s RequestStore) Get(id string) (QueueRequestRecord, error) {
	if !ValidRequestID(id) {
		return QueueRequestRecord{}, fmt.Errorf("%w %q: not a request ID", ErrUnknownRequest, id)
	}
	lock, err := s.lock(false)
	if err != nil {
		return QueueRequestRecord{}, err
	}
	if lock == nil {
		return QueueRequestRecord{}, fmt.Errorf("%w %s", ErrUnknownRequest, id)
	}
	defer releaseStoreLock(lock)
	return s.readRecord(id)
}

// Cancel atomically closes one pending request. A running request owns a lease
// and must be allowed to finish; a cancellation never signals a process.
func (s RequestStore) Cancel(id, detail string) (QueueRequestRecord, error) {
	return s.cancel(id, detail, false)
}

// CancelOwnSession narrows local owner cancellation to exclusive session work.
func (s RequestStore) CancelOwnSession(id, detail string) (QueueRequestRecord, error) {
	return s.cancel(id, detail, true)
}

func (s RequestStore) cancel(id, detail string, own bool) (QueueRequestRecord, error) {
	if !ValidRequestID(id) {
		return QueueRequestRecord{}, fmt.Errorf("%w %q: not a request ID", ErrUnknownRequest, id)
	}
	if len(detail) > 512 || !utf8.ValidString(detail) || strings.ContainsAny(detail, "\r\n") {
		return QueueRequestRecord{}, fmt.Errorf("%w: invalid cancellation reason", ErrRequestNotCancellable)
	}
	if _, err := s.Get(id); err != nil {
		return QueueRequestRecord{}, err
	}
	lock, err := s.lock(true)
	if err != nil {
		return QueueRequestRecord{}, err
	}
	defer releaseStoreLock(lock)
	rec, err := s.readRecord(id)
	if err != nil {
		return QueueRequestRecord{}, err
	}
	if rec.UID != os.Getuid() {
		return QueueRequestRecord{}, fmt.Errorf("%w: request owner differs", ErrRequestNotCancellable)
	}
	if own && !rec.ownedPending() {
		return QueueRequestRecord{}, fmt.Errorf("%w: expected exclusive pending work from this session", ErrRequestNotCancellable)
	}
	if rec.State == RequestCancelled {
		return rec, nil
	}
	if rec.State != RequestPending || rec.LeaseClaim != "" {
		return QueueRequestRecord{}, fmt.Errorf("%w: request is %s", ErrRequestNotCancellable, rec.State)
	}
	rec.State, rec.Reason, rec.CancelDetail = RequestCancelled, "cancelled_by_owner", detail
	rec.FinishedAt = time.Now().UTC()
	if err := s.writeRecord(rec); err != nil {
		return QueueRequestRecord{}, err
	}
	return rec, nil
}

// List reads the live requests, or with all every request the store keeps, in
// request order. A missing store is an empty list; nothing is created.
func (s RequestStore) List(all bool) ([]QueueRequestRecord, error) {
	lock, err := s.lock(false)
	if err != nil || lock == nil {
		return nil, err
	}
	defer releaseStoreLock(lock)
	records, err := s.readAll()
	if err != nil {
		return nil, err
	}
	if all {
		return records, nil
	}
	live := records[:0]
	for _, r := range records {
		if r.Live() {
			live = append(live, r)
		}
	}
	return live, nil
}

// LastByKey reads the latest request with key, or nil when there is none. The
// synchronous queue (TASK-636) can use it to decide about a finished
// asynchronous result for its own key.
func (s RequestStore) LastByKey(key string) (*QueueRequestRecord, error) {
	lock, err := s.lock(false)
	if err != nil || lock == nil {
		return nil, err
	}
	defer releaseStoreLock(lock)
	records, err := s.readAll()
	if err != nil {
		return nil, err
	}
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Key == key {
			return &records[i], nil
		}
	}
	return nil, nil
}

// submitOutcome says what submit returned.
type submitOutcome string

const (
	// submitRecorded: a new pending request was written.
	submitRecorded submitOutcome = "recorded"
	// submitLive: a live request with the key already existed.
	submitLive submitOutcome = "live"
	// submitFinished: the key's last request had finished.
	submitFinished submitOutcome = "finished"
)

type submitResult struct {
	ReviewIncomplete bool
	NotCreated       *IntakeResult
	Record           QueueRequestRecord
	Outcome          submitOutcome
	RerunLimit       bool
}

// submitWithDecision applies the dedup and --rerun rules to rec.Key under the exclusive
// lock and writes rec as a new pending request when they allow one. The rules
// are decided here, immediately before the rename, so a request another
// process created since the caller's checks is returned instead of duplicated.
func (s RequestStore) submitWithDecision(rec QueueRequestRecord, rerun bool, source QueueSubmission, decision *IntakeResult) (submitResult, error) {
	if limitedHeavy(rec) || localOptionalFull(rec) {
		expanded, err := expandedRepository(rec.CommonDir)
		if err != nil {
			return submitResult{}, fmt.Errorf("dva-queue-capacity.json: %w", err)
		}
		rec.expandedCapacity = expanded
	}
	proof, covered, migrations := s.capacityAncestors(rec)
	lock, err := s.lock(true)
	if err != nil {
		return submitResult{}, err
	}
	defer releaseStoreLock(lock)
	records, err := s.readAll()
	if err != nil {
		return submitResult{}, err
	}
	if rec.rangePlan != nil {
		snapshot, _ := s.rangeSnapshot(records, rec, rec.rangePlan.allowRetry)
		if !slices.Equal(rec.rangePlan.snapshot, snapshot) {
			return submitResult{}, errCumulativeChanged
		}
		rec.rangePlan = nil
	}
	var retire []QueueRequestRecord
	if decision == nil {
		decision, retire = capacityDecision(records, rec, source, proof)
		for _, prior := range s.coveredRows(records, covered) {
			if prior.EffectiveEstimate().Class == "heavy" && prior.RequestedAt.Before(time.Now()) {
				// capacityDecision is the only source of this refusal. A durable
				// replacement of a heavy request does not increase host load.
				decision = nil
			}
			retire = append(retire, prior)
		}
	}
	result, err := s.submitLocked(records, rec, rerun, source, decision, func(string) error { return nil })
	if err != nil || result.Outcome != submitRecorded || len(retire) == 0 {
		return result, err
	}
	current, err := s.readRecord(result.Record.ID)
	if err == nil {
		err = s.cancelWithMigrationsLocked(current, retire, covered, migrations)
	}
	if err == nil {
		current, err = s.readRecord(current.ID)
	}
	if err != nil {
		result.ReviewIncomplete = true
	} else {
		result.Record = current
	}
	return result, nil
}

// submitLocked selects the exact request under the store lock. A durable caller
// can bind its replay key before the selected record becomes observable.
func (s RequestStore) submitLocked(records []QueueRequestRecord, rec QueueRequestRecord, rerun bool, source QueueSubmission, decision *IntakeResult, bind func(string) error) (submitResult, error) {
	// Both regular intake and a newly admitted local route arrive here.
	rec.CancelSession = ""
	if rec.Executor == "" && rec.FederationScope == "" {
		rec.CancelSession = localCancelSession(rec.Key)
	}
	var same []QueueRequestRecord
	ids := make(map[string]bool, len(records))
	for _, r := range records {
		ids[r.ID] = true
		// A request may be pending again after a counted unknown result.
		// Cancelling it must preserve the key's retry budget.
		if r.Key == rec.Key && (r.State != RequestCancelled || r.Attempts != 0) {
			same = append(same, r)
		}
	}
	for _, r := range same {
		if r.Live() {
			if r.State == RequestPending && rec.QueuePriority == "urgent" && rec.PrioritySource == "request" {
				r.QueuePriority, r.PrioritySource = "urgent", "request"
			}
			if r.State == RequestRunning && r.Yielding {
				return submitResult{}, fmt.Errorf("request %s is yielding for urgent work; cannot join", r.ID)
			}
			if r.InterruptBy != "" {
				return submitResult{}, fmt.Errorf("request %s is interrupting for %s; cannot join", r.ID, r.InterruptBy)
			}
			// Repeating the same optional series is one obligation. A different
			// intent sharing this execution must still pin it against replacement.
			source.Outcome = "joined"
			if rec.replaceablePurpose() && r.replaceablePurpose() && r.sameReplacementScope(rec) {
				source.Outcome = "repeated"
			} else if r.joinsTarget(rec) {
				// A join here would pin the commit for good once it is integrated.
				r.promoteGroup(rec.SupersedeBranch)
				source.Outcome = "repeated"
			} else if r.LiveJoins != nil {
				*r.LiveJoins++
			}
			source.At = time.Now().UTC()
			// A foreign repeat also shares the request, even with zero live joins.
			if source.Outcome != "repeated" || rec.CancelSession != r.CancelSession {
				r.CancelSession = ""
			}
			r.observeSubmission(source)
			if err := bind(r.ID); err != nil {
				return submitResult{}, err
			}
			if err := s.writeRecord(r); err != nil {
				return submitResult{}, err
			}
			return submitResult{Record: r, Outcome: submitLive}, nil
		}
	}
	now := time.Now().UTC()
	// A local terminal record cannot authorize a new federated request. The
	// coordinator may have advanced the generation since the last observation.
	if rec.FederationScope != "" {
		same = nil
	}
	if len(same) > 0 {
		last := same[len(same)-1]
		if !rerun || last.State == RequestPass {
			return submitResult{Record: last, Outcome: submitFinished}, bind(last.ID)
		}
		if len(same) >= maxRequestsPerKey {
			return submitResult{Record: last, Outcome: submitFinished, RerunLimit: true}, nil
		}
		// "Last" is request order; a wall clock that stepped back must not
		// put the rerun before the request it reruns.
		if !now.After(last.RequestedAt) {
			now = last.RequestedAt.Add(time.Nanosecond)
		}
	} else if rec.FederationScope == "" && !rerun && rec.replaceablePurpose() && (rec.QueueSeries != "" || rec.targetGroup()) && !rec.Fresh {
		if prior := supersededReplay(records, rec); prior != nil {
			return submitResult{Record: *prior, Outcome: submitFinished}, nil
		}
	}
	if source.Kind == "ai_agent" && rec.QueuePurpose == "user" && source.PurposeReference == "" {
		reject := rejected(ReasonInvalidRequest, errors.New("new AI user requests require DVA_CI_PURPOSE_REF=user:<instruction-id>"))
		return submitResult{NotCreated: &reject}, nil
	}
	if decision != nil {
		return submitResult{NotCreated: decision}, nil
	}
	// A replacement can free a pending slot, but it still creates a request.
	// Check the feedback budget after all joins and replays, before binding.
	if refusal := sessionFeedbackLimit(records, rec, source, now); refusal != nil {
		return submitResult{NotCreated: refusal}, nil
	}
	for {
		id, err := newRequestID(now)
		if err != nil {
			return submitResult{}, err
		}
		if !ids[id] {
			rec.ID = id
			break
		}
	}
	if err := bind(rec.ID); err != nil {
		return submitResult{}, err
	}
	rec.expandedCapacity = false
	rec.Version = 1
	if rec.Base != "" {
		rec.Version = requestRecordVersion
	}
	rec.RequestedAt = now
	source.At, source.Outcome = now, "recorded"
	rec.observeSubmission(source)
	rec.LiveJoins = new(uint64)
	rec.FirstClaimedAt = time.Time{}
	rec.State = RequestPending
	rec.Attempts = 0
	rec.Reason = ""
	if rec.EnvFiles == nil {
		rec.EnvFiles = []RequestEnvFile{}
	}
	if rec.DrainAttempts == nil {
		rec.DrainAttempts = []DrainAttempt{}
	}
	if rec.StagedTree != "" {
		if err := rec.stagedRef(true); err != nil {
			return submitResult{}, storeError(fmt.Errorf("pin staged snapshot: %w", err))
		}
	}
	if err := s.writeRecord(rec); err != nil {
		// A directory sync can fail after rename. Retain the pin if the record exists.
		if rec.StagedTree != "" {
			if _, statErr := os.Lstat(filepath.Join(s.Dir, rec.ID+".json")); errors.Is(statErr, fs.ErrNotExist) {
				err = errors.Join(err, rec.stagedRef(false))
			}
		}
		return submitResult{}, err
	}
	return submitResult{Record: rec, Outcome: submitRecorded}, nil
}

func newRequestID(now time.Time) (string, error) {
	suffix, err := randomHex(4)
	if err != nil {
		return "", err
	}
	return now.UTC().Format("20060102T150405Z") + "-" + suffix, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random request ID: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// lock takes requests/lock: exclusive for a write, which creates the directory
// and lock file, shared for a read, which creates nothing and returns nil, nil
// when the store does not exist yet. Either waits at most requestStoreLockWait.
func (s RequestStore) lock(exclusive bool) (*os.File, error) {
	if s.Dir == "" {
		return nil, storeError(errors.New("no request store directory"))
	}
	// Before makeDir, so an unsupported platform creates nothing.
	if err := requestStoreSupported(); err != nil {
		return nil, storeError(err)
	}
	if exclusive {
		if err := s.makeDir(); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(s.Dir)
	if err != nil {
		if !exclusive && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, storeError(err)
	}
	if err := checkPrivateDir(info); err != nil {
		return nil, storeError(fmt.Errorf("%s: %w", s.Dir, err))
	}
	path := filepath.Join(s.Dir, "lock")
	var f *os.File
	if exclusive {
		f, err = openOrCreatePrivate(path)
	} else {
		f, err = openPrivateFile(path, os.O_RDONLY)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
	}
	if err != nil {
		return nil, storeError(fmt.Errorf("%s: %w", path, err))
	}
	deadline := time.Now().Add(requestStoreLockWait)
	for {
		err := flockTry(f, exclusive)
		if err == nil {
			return f, nil
		}
		if !lockContended(err) {
			_ = f.Close()
			return nil, storeError(fmt.Errorf("lock %s: %w", path, err))
		}
		if !time.Now().Before(deadline) {
			_ = f.Close()
			return nil, storeError(fmt.Errorf("%s stayed locked for more than %s", path, requestStoreLockWait))
		}
		time.Sleep(requestStorePoll)
	}
}

func releaseStoreLock(f *os.File) {
	_ = unlock(f)
	_ = f.Close()
}

// makeDir creates the store directory with mode 0700 regardless of umask.
func (s RequestStore) makeDir() error {
	if err := os.MkdirAll(filepath.Dir(s.Dir), 0o700); err != nil {
		return storeError(err)
	}
	err := os.Mkdir(s.Dir, 0o700)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return storeError(err)
	}
	if err := os.Chmod(s.Dir, 0o700); err != nil {
		return storeError(err)
	}
	return nil
}

// openOrCreatePrivate opens the lock file, creating it when it is missing.
func openOrCreatePrivate(path string) (*os.File, error) {
	f, err := openPrivateFile(path, os.O_RDWR)
	if !errors.Is(err, fs.ErrNotExist) {
		return f, err
	}
	f, err = createPrivateFile(path)
	if errors.Is(err, fs.ErrExist) {
		return openPrivateFile(path, os.O_RDWR)
	}
	return f, err
}

func checkPrivateDir(info os.FileInfo) error {
	if err := requestStoreSupported(); err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return errors.New("not a directory")
	}
	if info.Mode().Perm() != 0o700 || !fileOwned(info) {
		return errors.New("not a current-user-owned directory with mode 0700")
	}
	return nil
}

// readAll reads every record in request order. The caller holds the lock.
// Temporary files from an interrupted write do not have the record name form
// and are skipped.
func (s RequestStore) readAll() ([]QueueRequestRecord, error) {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, storeError(err)
	}
	var records []QueueRequestRecord
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !ValidRequestID(id) {
			continue
		}
		r, err := s.readRecord(id)
		if errors.Is(err, ErrUnknownRequest) {
			// The directory listed it under the lock, so a missing record is
			// a store fault too, named by its path.
			err = recordError(filepath.Join(s.Dir, e.Name()), errors.New("listed but missing under the store lock"))
		}
		if err != nil {
			return nil, err
		}
		records = append(records, r)
	}
	sort.SliceStable(records, func(i, j int) bool {
		if !records[i].RequestedAt.Equal(records[j].RequestedAt) {
			return records[i].RequestedAt.Before(records[j].RequestedAt)
		}
		return records[i].ID < records[j].ID
	})
	return records, nil
}

// readRecord opens <id>.json without following a symlink and accepts only a
// current-user-owned regular file with mode 0600.
func (s RequestStore) readRecord(id string) (QueueRequestRecord, error) {
	return s.readRecordBound(id, nil)
}

func (s RequestStore) readRecordBound(id string, binding *string) (QueueRequestRecord, error) {
	path := filepath.Join(s.Dir, id+".json")
	f, err := openPrivateFile(path, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return QueueRequestRecord{}, fmt.Errorf("%w %s", ErrUnknownRequest, id)
	}
	if err != nil {
		return QueueRequestRecord{}, recordError(path, err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxRequestRecordBytes+1))
	if err != nil {
		return QueueRequestRecord{}, recordError(path, err)
	}
	if len(data) > maxRequestRecordBytes {
		return QueueRequestRecord{}, recordError(path, fmt.Errorf("exceeds %d bytes", maxRequestRecordBytes))
	}
	var r QueueRequestRecord
	if err := json.Unmarshal(data, &r); err != nil {
		return QueueRequestRecord{}, recordError(path, err)
	}
	switch {
	case r.Version > requestRecordVersion:
		return QueueRequestRecord{}, recordError(path, fmt.Errorf("%w: version %d, this dva reads %d", errRecordNewer, r.Version, requestRecordVersion))
	case r.Version != 1 && r.Version != requestRecordVersion:
		return QueueRequestRecord{}, recordError(path, fmt.Errorf("unsupported record version %d", r.Version))
	case (r.Version == requestRecordVersion) != (r.Base != ""):
		return QueueRequestRecord{}, recordError(path, errors.New("request base does not match the record version"))
	case r.ID != id:
		return QueueRequestRecord{}, recordError(path, fmt.Errorf("record ID %q does not match the file name", r.ID))
	}
	if binding != nil {
		if err := bindRequest(data, r, binding); err != nil {
			return QueueRequestRecord{}, err
		}
	}
	return r, nil
}

// writeRecord writes rec through a private temporary file and a rename, so a
// reader sees the old record or the new one, never a partial one. The caller
// holds the exclusive lock.
func (s RequestStore) writeRecord(rec QueueRequestRecord) (retErr error) {
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return storeError(err)
	}
	data = append(data, '\n')
	if len(data) > maxRequestRecordBytes {
		return storeError(fmt.Errorf("request record exceeds %d bytes", maxRequestRecordBytes))
	}
	if err := s.writePrivate(rec.ID+".json", data); err != nil {
		return err
	}
	if rec.StagedTree != "" && !rec.Live() {
		if err := rec.stagedRef(false); err != nil {
			// The terminal result is already durable. A missing repository or
			// moved ref must not turn cancellation into failure or halt the host queue.
			fmt.Fprintf(os.Stderr, "dva ci: saved request %s, staged ref cleanup failed: %v\n", rec.ID, err)
		}
	}
	return nil
}

func (s RequestStore) writePrivate(name string, data []byte) (retErr error) {
	suffix, err := randomHex(4)
	if err != nil {
		return storeError(err)
	}
	tmp := filepath.Join(s.Dir, "."+name+".tmp-"+suffix)
	f, err := createPrivateFile(tmp)
	if err != nil {
		return storeError(fmt.Errorf("%s: %w", tmp, err))
	}
	defer func() {
		if retErr != nil {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return storeError(fmt.Errorf("%s: %w", tmp, err))
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return storeError(fmt.Errorf("%s: %w", tmp, err))
	}
	if err := f.Close(); err != nil {
		return storeError(fmt.Errorf("%s: %w", tmp, err))
	}
	final := filepath.Join(s.Dir, name)
	if err := os.Rename(tmp, final); err != nil {
		return storeError(err)
	}
	dir, err := os.Open(s.Dir)
	if err != nil {
		return storeError(err)
	}
	defer func() { _ = dir.Close() }()
	if err := dir.Sync(); err != nil {
		return storeError(fmt.Errorf("sync %s: %w", s.Dir, err))
	}
	return nil
}
