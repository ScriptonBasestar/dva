package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// queuePoll is how often a queued request re-tries a contended lock. Tests shorten it.
var queuePoll = 250 * time.Millisecond

// gatePoll caps how long a request held by the window gate sleeps before it
// samples the host and the clock again. Tests shorten it.
var gatePoll = 30 * time.Second

// queueNow and sampleHost are the clock and host reader the gate uses. Tests
// replace them.
var (
	queueNow   = time.Now
	sampleHost = SampleHost
)

// queueBudget bounds a keyed request's waits by --wait. Tests replace it to end
// the budget on an event instead of elapsed time.
var queueBudget = context.WithTimeout

// QueueObservation describes how `dva ci --queue --wait` obtained a report. It
// is part of the command output only: receipts on disk stay exactly what Run
// wrote.
type QueueObservation struct {
	// Role is "leader" when this request executed the profile and "joined" when it
	// received the result of an identical run another request executed.
	Role string `json:"role"`
	// Waited is how long the request queued, as a Go duration string.
	Waited string `json:"waited"`
	// Key is the request key digest identical requests share.
	Key string `json:"key"`
}

// ErrQueueWait means the --wait budget ended before this request could run or
// join a run. Only this request detaches; runs already started continue.
var ErrQueueWait = errors.New("dva ci queue wait ended before the profile could run")

// QueueWaitError is the ErrQueueWait a keyed request returns. Head is the commit
// the request key named, so the CLI can hand the request to the asynchronous
// queue for that same commit (dva TASK-637); Gate is the window gate's last
// reason for holding the request, empty when another wait ended it.
type QueueWaitError struct {
	Head string
	Gate string
}

func (e *QueueWaitError) Error() string {
	if e.Gate != "" {
		return ErrQueueWait.Error() + ": " + e.Gate
	}
	return ErrQueueWait.Error()
}

// Is makes errors.Is(err, ErrQueueWait) hold for every queue wait end.
func (e *QueueWaitError) Is(target error) bool { return target == ErrQueueWait }

// QueueRequest is what a synchronous queued run needs beyond Options.
type QueueRequest struct {
	// Wait bounds the time spent queued: on locks, behind the window gate and
	// behind other holders of the root. It does not bound a started run.
	Wait time.Duration
	// Schedule is the host window file (ReadSchedule).
	Schedule *Schedule
	// Key names the loaded config file and env_file declarations.
	Key KeySource
}

// flightRecord is the shared state behind a flight lock. A joiner reads it only
// after the holder released the lock, and a holder writes "pending" before
// anything else, so a joiner sees "done" only for a run that finished.
type flightRecord struct {
	State string `json:"state"`
	// Receipt is the absolute receipt path: requests of different worktrees may
	// keep receipts in different state directories.
	Receipt string `json:"receipt,omitempty"`
	// Profile is the digest of the resolved profile that ran.
	Profile string `json:"profile,omitempty"`
}

// RunQueued runs a profile as a synchronous queued request (`dva ci --queue
// --wait`). Requests with one RequestKey share one execution: the first takes
// the host-level flight lock and runs, the rest wait on it and receive that
// run's receipt when it is a finished verdict on their own inputs. The window
// gate (devenv ADR-0013) holds a request until it may start, and other
// requests for the same root wait their turn on the root queue lock instead of
// returning busy. The profile must declare admission and a timeout, and the
// host resource policy must be configured, so every queued execution also
// waits for a host lease.
func RunQueued(ctx context.Context, opts Options, req QueueRequest) (report Report, retErr error) {
	releaseWorktree, err := acquireCIWorktree(opts.Root)
	if err != nil {
		return report, err
	}
	defer releaseWorktree()
	// DVA_DEADLINE is checked and bound before any wait, so neither a lock wait
	// nor a joined result outlives the caller's budget.
	ext, err := deadline.Start(time.Now())
	if err != nil {
		return report, err
	}
	ctx, cancelExternal := ext.Bound(ctx)
	defer cancelExternal()
	if req.Wait <= 0 {
		return report, errors.New("--wait requires a positive duration")
	}
	if req.Schedule == nil {
		return report, fmt.Errorf("--queue --wait requires a ci schedule: set --schedule or %s", ScheduleEnv)
	}
	if opts.Profile.Admission == nil {
		return report, fmt.Errorf("--queue requires profile %q to declare admission", opts.ProfileName)
	}
	policyPath, present := lookupCIEnvironment(opts.Env, "DVA_RESOURCE_POLICY")
	if !present || policyPath == "" {
		return report, errors.New("--queue requires DVA_RESOURCE_POLICY: queued runs always take a host resource lease")
	}
	if os.Getenv(parentRunEnv) != "" || environmentValue(opts.Env, parentRunEnv) != "" {
		return report, errors.New("--queue is unavailable inside another dva ci run: a nested run must not wait on its parent")
	}
	if _, composing := compositionGrantValue(opts.Env); composing {
		return report, errors.New("--queue is unavailable for composed child runs")
	}
	if opts.Root == "" {
		return report, errors.New("ci root is required")
	}
	policy, _, err := resourceadmission.ReadPolicy(policyPath)
	if err != nil {
		return report, fmt.Errorf("read resource policy: %w", err)
	}
	aging, err := time.ParseDuration(policy.AgingInterval)
	if err != nil {
		return report, fmt.Errorf("resource policy aging_interval: %w", err)
	}
	if err := req.Schedule.CheckPolicy(aging); err != nil {
		return report, err
	}
	limits, heavy, err := queueLimits(opts)
	if err != nil {
		return report, err
	}
	// The leader's own admission is a queue-pool lease (dva TASK-638 «CPU
	// 몫»), so a job that can never fit the share is refused before it waits.
	admission := opts.Profile.Admission
	if err := resourceadmission.CheckQueueShare(policy, admission.Class, resourceadmission.QueueCores(admission.Class, admission.DeclaredCores())); err != nil {
		return report, err
	}
	opts.QueueShare = true
	limit, err := req.Schedule.EffectiveLimit(limits)
	if err != nil {
		return report, err
	}
	if heavy {
		// The gate starts heavy work only when now + limit stays before the
		// next focus start. A limit above the longest such room in the wait
		// would hold the request for its whole budget, so it is refused now.
		// The horizon is at least a week, so a short wait still waits rather
		// than being refused for the hour it asks. The room depends only on
		// the calendar, so it reads the real clock: queueNow is the gate
		// clock, consulted once the request waits.
		now := time.Now()
		until := now.Add(max(req.Wait, 7*24*time.Hour))
		if room := req.Schedule.LongestHeavyRoom(now, until); limit > room {
			return report, fmt.Errorf("heavy profile %q cannot start before its wait ends: its effective limit %s exceeds %s, the most time any start before %s leaves before a focus window", opts.ProfileName, limit, room, until.In(req.Schedule.location).Format("2006-01-02 15:04 MST"))
		}
	}
	return runFlight(ctx, opts, req, heavy, limit)
}

// Only scheduled requests have a schedule. Direct callers use the same
// flight and root serialization but retain interactive resource priority.
func runFlight(ctx context.Context, opts Options, req QueueRequest, heavy bool, limit time.Duration) (report Report, retErr error) {
	profileDigest, err := resolvedProfileDigest(opts)
	if err != nil {
		return report, err
	}
	root, err := canonicalPath(opts.Root)
	if err != nil {
		return report, fmt.Errorf("canonicalize ci root: %w", err)
	}
	receipts, err := stateDirectory(opts.StateDir)
	if err != nil {
		return report, err
	}
	if err := os.MkdirAll(receipts, 0o700); err != nil {
		return report, err
	}
	if receipts, err = canonicalPath(receipts); err != nil {
		return report, err
	}
	lockState := opts.lockDirectory
	if lockState == "" {
		if lockState, err = stateDirectory(""); err != nil {
			return report, err
		}
	}
	attestation, err := fingerprint(ctx, root)
	if err != nil {
		if ctx.Err() != nil {
			// DVA_DEADLINE or the caller ended the request while it was keyed.
			return report, context.Cause(ctx)
		}
		return report, fmt.Errorf("measure ci inputs: %w", err)
	}
	if !attestation.Available || (req.Schedule == nil && attestation.Commit == "") {
		if req.Schedule == nil {
			opts.WaitReporter.begin()
			if w := opts.directWait; w != nil {
				w.start(ctx, req.Wait, opts)
				defer w.stop()
			}
			return Run(ctx, opts) // non-Git projects have no shareable identity
		}
		return report, fmt.Errorf("--queue needs measurable Git inputs: %s", attestation.Reason)
	}
	keyCtx := ctx
	rekey := func(a Attestation) (RequestKey, error) {
		k, e := requestKey(keyCtx, root, opts, req.Key, a)
		if e == nil && req.Schedule == nil {
			k.direct, e = directIdentity(keyCtx, root, opts, profileDigest+":"+a.Before)
		}
		return k, e
	}
	key, err := rekey(attestation)
	if err != nil {
		if ctx.Err() != nil {
			return report, context.Cause(ctx)
		}
		return report, err
	}
	digest, err := key.Digest()
	if err != nil {
		return report, err
	}
	// The wait budget starts once the request is keyed: measuring the inputs
	// is not queueing.
	started := time.Now()
	opts.WaitReporter.begin()
	var waitCtx context.Context
	if w := opts.directWait; w != nil {
		w.root, w.head = root, attestation.Commit
		w.start(ctx, req.Wait, opts)
		defer w.stop()
		waitCtx = w.ctx
		keyCtx = waitCtx
	} else {
		var cancel context.CancelFunc
		waitCtx, cancel = queueBudget(ctx, req.Wait)
		defer cancel()
	}
	waitErr := func(cause error, gate string) error {
		if ctx.Err() != nil {
			// DVA_DEADLINE or the caller ended the request, not --wait.
			return context.Cause(ctx)
		}
		if opts.directWait != nil && waitCtx.Err() != nil {
			return context.Cause(waitCtx)
		}
		if errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, context.Canceled) {
			return &QueueWaitError{Head: key.Head, Gate: gate}
		}
		return cause
	}
	observe := func(r *Report, role string, waited time.Duration) {
		r.Queue = &QueueObservation{Role: role, Waited: waited.String(), Key: digest}
	}

	flight, contended, err := waitLock(waitCtx, lockState, "flight", digest)
	if err != nil {
		return report, waitErr(err, "")
	}
	defer func() {
		if err := releaseLockChecked(flight); err != nil && opts.directWait != nil {
			opts.directWait.cleanupUncertain = true
		}
	}()
	if contended && opts.shared == nil {
		joined, ok, err := joinFlight(keyCtx, flight, root, opts, profileDigest, started, rekey, digest)
		if opts.directWait != nil && waitCtx.Err() != nil {
			return report, context.Cause(waitCtx)
		}
		if err != nil {
			return report, err
		}
		if ok {
			observe(&joined, "joined", time.Since(started))
			return joined, joinedError(joined)
		}
	}
	if err := writeFlight(flight, flightRecord{State: "pending"}); err != nil {
		return report, err
	}
	if req.Schedule == nil {
		opts.deviceCheck = func(checkCtx context.Context, a Attestation) error {
			current, e := requestKey(checkCtx, root, opts, req.Key, a)
			if e != nil {
				return e
			}
			current.direct, e = directIdentity(checkCtx, root, opts, profileDigest+":"+a.Before)
			if e != nil {
				return e
			}
			got, e := current.Digest()
			if e != nil {
				return e
			}
			if got != digest || a.Before != attestation.Before {
				return changedCandidate(opts)
			}
			return nil
		}
	}
	var waited time.Duration
	readmitted := false
	for {
		if req.Schedule != nil {
			if reason, err := waitForGate(waitCtx, req.Schedule, heavy, limit); err != nil {
				return report, waitErr(err, reason)
			}
		}
		opts.directWait.phase("root")
		queue, _, err := waitLock(waitCtx, lockState, "queue", root)
		if err != nil {
			return report, waitErr(err, "")
		}
		// Time passed on the queue lock: the gate decides again at start.
		if req.Schedule != nil && !req.Schedule.Gate(queueNow(), heavy, limit, sampleHost()).Start {
			if err := releaseLockChecked(queue); err != nil {
				return report, err
			}
			continue
		}
		waited = time.Since(started)
		report, retErr = opts.shared.run(ctx, opts, func() (Report, error) { return Run(ctx, opts) })
		if err := releaseLockChecked(queue); err != nil && opts.directWait != nil {
			opts.directWait.cleanupUncertain = true
			break
		}
		// A lock conflict after pressure recovery must not acquire a third
		// lease or drop a release error joined with BusyError.
		if readmitted {
			break
		}
		// Only the original local error survives a clean release and receipt write.
		// Re-enter this flight once, retaining the wait deadline and input check.
		if w := opts.directWait; w != nil && w.attempts == 1 && w.pressureHold != nil &&
			retErr == w.pressureHold && waitCtx.Err() == nil && !report.CleanupUncertain &&
			len(report.Steps) == 0 && report.Admission != nil && report.Admission.Outcome == "completed" {
			_, _ = fmt.Fprintf(queueWarnings(opts), "ci released admission before first step: %v; waiting once more (receipt %s)\n", retErr, report.ID)
			readmitted = true
			report, retErr = Report{}, nil
			continue
		}
		busy, isBusy := errors.AsType[*BusyError](retErr)
		if !isBusy || (busy.Conflict.Kind != "root" && busy.Conflict.Kind != "resource") {
			break
		}
		// A caller outside the queue holds the root or a shared lock. Wait for it
		// within the --wait budget; Run never waits on its own. The busy report
		// names the other run and this request ran nothing, so it is dropped:
		// a budget that ends at any later wait must not return it either.
		report = Report{}
		opts.directWait.phase(busy.Conflict.Kind)
		select {
		case <-waitCtx.Done():
			return report, errors.Join(retErr, waitErr(waitCtx.Err(), ""))
		case <-time.After(queuePoll):
		}
		retErr = nil
	}
	// A run whose HEAD moved after keying measured another commit, so only a
	// run of the keyed commit is offered to waiters.
	if opts.shared == nil && !errors.Is(retErr, ErrSuperseded) && report.ID != "" && joinableStatus(report.Status) && strings.EqualFold(report.Attestation.Commit, key.Head) {
		record := flightRecord{State: "done", Receipt: filepath.Join(receipts, report.ID+".json"), Profile: profileDigest}
		if err := writeFlight(flight, record); err != nil {
			// The verdict stands; waiters only lose the chance to join it.
			_, _ = fmt.Fprintf(queueWarnings(opts), "dva ci: warning: %v; waiting requests will run the profile themselves\n", err)
		}
	}
	if w := opts.directWait; w != nil {
		w.stop()
		waited = w.elapsed
	}
	observe(&report, "leader", waited)
	if errors.Is(retErr, ErrSuperseded) {
		report.Queue.Role = "superseded"
	}
	return report, retErr
}

// waitForGate sleeps until the schedule lets the request start or ctx ends. It
// returns the last reason the gate held the request.
func waitForGate(ctx context.Context, s *Schedule, heavy bool, limit time.Duration) (string, error) {
	for {
		d := s.Gate(queueNow(), heavy, limit, sampleHost())
		if d.Start {
			return "", nil
		}
		select {
		case <-ctx.Done():
			return d.Reason, ctx.Err()
		case <-time.After(gatePoll):
		}
	}
}

// queueLimits reads the declared durations and class of the resolved profile.
func queueLimits(opts Options) (ProfileLimits, bool, error) {
	declared := &config.Config{CI: &config.CIConfig{Profiles: map[string]config.CIProfile{opts.ProfileName: opts.Profile}}}
	resolved, err := declared.ResolveCIProfile(opts.ProfileName)
	if err != nil {
		return ProfileLimits{}, false, err
	}
	if resolved.Admission == nil {
		return ProfileLimits{}, false, fmt.Errorf("--queue requires profile %q to declare admission", opts.ProfileName)
	}
	var limits ProfileLimits
	if resolved.Timeout != "" {
		if limits.Timeout, err = time.ParseDuration(resolved.Timeout); err != nil {
			return ProfileLimits{}, false, fmt.Errorf("ci profile %q timeout: %w", opts.ProfileName, err)
		}
	}
	if resolved.Admission.WaitTimeout != "" {
		if limits.WaitTimeout, err = time.ParseDuration(resolved.Admission.WaitTimeout); err != nil {
			return ProfileLimits{}, false, fmt.Errorf("ci profile %q admission wait_timeout: %w", opts.ProfileName, err)
		}
	}
	return limits, resolved.Admission.Class == "heavy", nil
}

// resolvedProfileDigest hashes the profile as declared, so a joiner whose
// configuration resolves to a different profile under the same name runs its
// own.
func resolvedProfileDigest(opts Options) (string, error) {
	profile, err := json.Marshal(opts.Profile)
	if err != nil {
		return "", fmt.Errorf("encode ci profile: %w", err)
	}
	sum := sha256.Sum256(profile)
	return hex.EncodeToString(sum[:]), nil
}

func queueWarnings(opts Options) io.Writer {
	if opts.Output != nil {
		return opts.Output
	}
	return os.Stderr
}

func canonicalPath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

// waitLock takes an exclusive lock, polling while another process holds it.
// contended reports whether this request had to wait for another holder.
func waitLock(ctx context.Context, state, kind, key string) (f *os.File, contended bool, err error) {
	p := lockPath(state, kind, key)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, false, err
	}
	f, err = os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, fmt.Errorf("open CI %s lock: %w", kind, err)
	}
	for {
		err = tryLock(f)
		if err == nil {
			return f, contended, nil
		}
		if !lockContended(err) {
			_ = f.Close()
			return nil, false, fmt.Errorf("acquire CI %s lock: %w", kind, err)
		}
		contended = true
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, false, ctx.Err()
		case <-time.After(queuePoll):
		}
	}
}

func releaseLock(f *os.File) { _ = releaseLockChecked(f) }

func releaseLockChecked(f *os.File) error {
	if f == nil {
		return nil
	}
	return errors.Join(unlock(f), f.Close())
}

func writeFlight(f *os.File, record flightRecord) error {
	b, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("record ci flight: %w", err)
	}
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("record ci flight: %w", err)
	}
	if _, err := f.WriteAt(append(b, '\n'), 0); err != nil {
		return fmt.Errorf("record ci flight: %w", err)
	}
	return nil
}

// readFlight returns the record, or a zero record when the file is empty or not
// a record this version wrote; either means run the profile again.
func readFlight(f *os.File) (flightRecord, error) {
	b, err := io.ReadAll(io.NewSectionReader(f, 0, 8192))
	if err != nil {
		return flightRecord{}, fmt.Errorf("read ci flight: %w", err)
	}
	var r flightRecord
	if json.Unmarshal(b, &r) != nil {
		return flightRecord{}, nil
	}
	return r, nil
}

// joinFlight decides, after waiting on a contended flight lock, whether the run
// that held it produced a result this request may take as its own. Anything short
// of a finished verdict on the inputs this request has now means run it again:
// a dead leader leaves "pending", a timed-out, canceled or busy run is not a
// verdict on the inputs, and a run that finished before this request arrived
// was not in flight for it. The request is keyed again at join time, so an
// env_file or HEAD that changed while it waited makes it run itself.
func joinFlight(ctx context.Context, flight *os.File, root string, opts Options, profileDigest string, arrived time.Time, rekey func(Attestation) (RequestKey, error), wantKey string) (Report, bool, error) {
	record, err := readFlight(flight)
	if err != nil {
		return Report{}, false, err
	}
	if record.State != "done" || record.Profile != profileDigest || !filepath.IsAbs(record.Receipt) {
		return Report{}, false, nil
	}
	id := strings.TrimSuffix(filepath.Base(record.Receipt), ".json")
	if !safeID(id) || filepath.Base(record.Receipt) != id+".json" {
		return Report{}, false, nil
	}
	b, err := os.ReadFile(record.Receipt)
	if os.IsNotExist(err) {
		return Report{}, false, nil
	}
	if err != nil {
		return Report{}, false, fmt.Errorf("read joined ci receipt %s: %w", id, err)
	}
	var r Report
	if err := json.Unmarshal(b, &r); err != nil {
		return Report{}, false, fmt.Errorf("read joined ci receipt %s: %w", id, err)
	}
	if r.ID != id || r.Profile != opts.ProfileName || r.Subproject != opts.Subproject || r.Fresh != (opts.Fresh || opts.Profile.Fresh) || !joinableStatus(r.Status) || !matchesCIContractEvidence(r, opts) {
		return Report{}, false, nil
	}
	if r.FinishedAt.Before(arrived) {
		return Report{}, false, nil
	}
	if !r.Attestation.Available || r.Attestation.Before == "" || r.Attestation.Before != r.Attestation.After {
		return Report{}, false, nil
	}
	now, err := fingerprint(ctx, root)
	if err != nil {
		return Report{}, false, fmt.Errorf("measure ci inputs: %w", err)
	}
	if !now.Available || now.Before != r.Attestation.Before {
		return Report{}, false, nil
	}
	key, err := rekey(now)
	if err != nil {
		return Report{}, false, fmt.Errorf("key the request again before joining: %w", err)
	}
	if digest, err := key.Digest(); err != nil || digest != wantKey {
		return Report{}, false, err
	}
	// The fingerprint covers only the root's subtree; Head stands for the rest
	// of the repository. A leader whose HEAD moved while it waited ran another
	// commit with the same subtree, which is not this request's result.
	if !strings.EqualFold(r.Attestation.Commit, key.Head) {
		return Report{}, false, nil
	}
	if key.Base != "" && (r.Request == nil || r.Request.Base != key.Base) {
		return Report{}, false, nil
	}
	return r, true, nil
}

// joinableStatus is a finished verdict on the measured inputs.
func joinableStatus(status string) bool { return status == "succeeded" || status == "failed" }

func joinedError(r Report) error {
	if r.Status == "succeeded" {
		return nil
	}
	if r.Error != "" {
		return fmt.Errorf("joined ci run %s %s: %s", r.ID, r.Status, r.Error)
	}
	return fmt.Errorf("joined ci run %s %s", r.ID, r.Status)
}
