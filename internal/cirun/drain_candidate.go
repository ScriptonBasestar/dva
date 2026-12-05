package cirun

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

type outcomeKind int

const (
	// outcomeHeld leaves the request pending; the drain goes on.
	outcomeHeld outcomeKind = iota
	// outcomeDone finished the request (skipped, joined); the drain goes on.
	outcomeDone
	// outcomeRan ran the request; the drain samples the host again.
	outcomeRan
	// outcomeStop ends the drain with state.
	outcomeStop
)

type candidateOutcome struct {
	kind  outcomeKind
	state string
	err   error
}

func stopWith(state string, err error) candidateOutcome {
	return candidateOutcome{kind: outcomeStop, state: state, err: err}
}

func (d *drainer) cleanupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), drainCleanupTimeout)
}

// removeTree removes this drain's tree for h; a tree it cannot remove is
// retained with the reason.
func (d *drainer) removeTree(ctx context.Context, h string) {
	cctx, cancel := d.cleanupContext(ctx)
	defer cancel()
	if reason := d.dirs.removeTree(cctx, h); reason != "" {
		d.retain(DrainRetained{Path: d.dirs.treePath(h), Reason: reason})
	}
}

// hold records a decision that leaves the request pending.
func (d *drainer) hold(rec QueueRequestRecord, reason string, note drainNote) candidateOutcome {
	if err := d.paths.Store.noteAttempt(rec.ID, reason, note, queueNow()); err != nil {
		return stopWith(DrainStoreError, err)
	}
	d.doc.Processed.Held++
	return candidateOutcome{kind: outcomeHeld}
}

// finish records a result. An unknown result under max_attempts is pending
// again and held from this drain.
func (d *drainer) finish(rec QueueRequestRecord, res drainResult, kind outcomeKind) candidateOutcome {
	updated, err := d.paths.Store.recordResult(rec.ID, res, d.sched.MaxAttempts, queueNow())
	if err != nil {
		return stopWith(DrainStoreError, err)
	}
	switch {
	case res.Reason == ReasonJoined:
		d.doc.Processed.Joined++
	case res.State == RequestSkipped:
		d.doc.Processed.Skipped++
	}
	if updated.State == RequestPending {
		d.excluded[rec.ID] = true
		if kind == outcomeDone {
			kind = outcomeHeld
		}
	}
	return candidateOutcome{kind: kind}
}

// revert returns a request the drain took out without a result and stops the
// drain with state.
func (d *drainer) revert(rec QueueRequestRecord, reason string, note drainNote, state string, cause error) candidateOutcome {
	if err := d.paths.Store.revertPending(rec.ID, reason, note, queueNow()); err != nil {
		return stopWith(DrainStoreError, errors.Join(cause, err))
	}
	return stopWith(state, cause)
}

// estimateOf is the record's values the filter reads: the last drain's head
// values before the request's own.
func estimateOf(rec QueueRequestRecord) RequestEstimate {
	if rec.DrainEstimate != nil {
		return *rec.DrainEstimate
	}
	return rec.Estimate
}

// candidate is «drain 한 번» 4.0–4.4 for one pending request.
func (d *drainer) candidate(ctx context.Context, rec QueueRequestRecord) candidateOutcome {
	h := drainTreeHash(rec.CommonDir)
	tree := d.dirs.treePath(h)
	note := drainNote{Env: d.env}
	// 4.0: a tree of this repository is still there.
	if _, err := os.Lstat(tree); !errors.Is(err, fs.ErrNotExist) {
		reason := ReasonWorktreeRetained
		if err != nil {
			reason = err.Error()
		}
		d.retain(DrainRetained{Path: tree, Reason: reason})
		// The attempt line carries why the path is kept: a recovery receipt
		// step 3 could not read, the claim's state, or this Lstat error.
		if why := d.retainedReason(tree); why != ReasonWorktreeRetained {
			note.Detail = why
		}
		return d.hold(rec, ReasonWorktreeRetained, note)
	}
	// The filter: the record's values decide without a tree, except a heavy
	// exceeds_window, which 4.3 decides from the head.
	est := estimateOf(rec)
	if limits, err := estimateLimits(est); err == nil && est.Timeout != "" && est.WaitTimeout != "" {
		heavy := est.Class == "heavy"
		if now := queueNow(); !drainExceedsWindow(d.sched, now, heavy, limits) {
			if ok, reason, err := drainPick(d.sched, now, heavy, limits, d.host); err == nil && !ok {
				return d.hold(rec, reason, note)
			}
		}
	}
	// 4.1: the work tree.
	if err := d.dirs.writePair(h, pairFile{CommonDir: rec.CommonDir, RequestID: rec.ID}); err != nil {
		return stopWith(DrainStoreError, err)
	}
	if !reachable(ctx, rec.CommonDir, rec.Head) {
		return d.skipTree(ctx, h, rec, ReasonUnreachable, note, fmt.Errorf("common directory %s or head %s is not reachable", rec.CommonDir, rec.Head))
	}
	if err := addTree(ctx, rec.CommonDir, tree, rec.Head); err != nil {
		d.removeTree(ctx, h)
		if ctx.Err() != nil {
			return stopWith(DrainSignaled, context.Cause(ctx))
		}
		d.warnf("request %s: worktree add: %v", rec.ID, err)
		return d.finish(rec, drainResult{State: RequestUnknown, Reason: ReasonWorktreeAddFailed, Counted: true, Note: note}, outcomeDone)
	}
	if sparse, err := sparseCheckout(ctx, tree); err != nil || sparse {
		if err != nil {
			d.removeTree(ctx, h)
			if ctx.Err() != nil {
				return stopWith(DrainSignaled, context.Cause(ctx))
			}
			d.warnf("request %s: read core.sparseCheckout: %v", rec.ID, err)
			return d.finish(rec, drainResult{State: RequestUnknown, Reason: ReasonWorktreeAddFailed, Counted: true, Note: note}, outcomeDone)
		}
		return d.skipTree(ctx, h, rec, ReasonSparseCheckout, note, errors.New("the work tree has core.sparseCheckout set"))
	}
	// 4.2: the head config.
	dc, estimate, skip := readDrainConfig(ctx, rec, tree, d.policy)
	note.Estimate = estimate
	if skip != nil {
		return d.skipTree(ctx, h, rec, skip.Reason, note, skip.Err)
	}
	// 4.3: the window from the head values, at this time.
	heavy := dc.class == "heavy"
	now := queueNow()
	if heavy && drainExceedsWindow(d.sched, now, heavy, dc.limits) {
		return d.skipTree(ctx, h, rec, ReasonExceedsWindow, note, errors.New("the heavy job cannot start before the next focus window"))
	}
	ok, reason, err := drainPick(d.sched, now, heavy, dc.limits, sampleHost())
	if err != nil {
		return d.skipTree(ctx, h, rec, ReasonConfigError, note, err)
	}
	if !ok {
		d.removeTree(ctx, h)
		return d.hold(rec, reason, note)
	}
	return d.flight(ctx, h, rec, dc, note)
}

// skipTree removes the tree and finishes the request skipped.
func (d *drainer) skipTree(ctx context.Context, h string, rec QueueRequestRecord, reason string, note drainNote, cause error) candidateOutcome {
	d.removeTree(ctx, h)
	if ctx.Err() != nil {
		return stopWith(DrainSignaled, context.Cause(ctx))
	}
	d.warnf("request %s skipped (%s): %v", rec.ID, reason, cause)
	return d.finish(rec, drainResult{State: RequestSkipped, Reason: reason, Note: note}, outcomeDone)
}

// tryFlight takes the flight lock of key without waiting: the file the
// synchronous queue's waitLock opens, locked once.
func tryFlight(state, key string) (*os.File, error) {
	p := lockPath(state, "flight", key)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open CI flight lock: %w", err)
	}
	if err := tryLock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// flight is 4.4: the flight lock, the join decision, admission, the claim,
// the run and its result.
func (d *drainer) flight(ctx context.Context, h string, rec QueueRequestRecord, dc drainConfig, note drainNote) candidateOutcome {
	profileDigest, err := resolvedProfileDigest(dc.opts)
	if err != nil {
		return d.skipTree(ctx, h, rec, ReasonConfigError, note, err)
	}
	flight, err := tryFlight(d.state, rec.Key)
	if err != nil {
		d.removeTree(ctx, h)
		if lockContended(err) {
			return d.hold(rec, ReasonFlightBusy, note)
		}
		// The flight lock is CI state on disk; only the join decision
		// below is join_check_error.
		return stopWith(DrainStoreError, fmt.Errorf("take flight lock: %w", err))
	}
	defer releaseLock(flight)
	// The run root is this drain's own work tree: a path it cannot resolve
	// is drain state on disk, not the request's config.
	root, err := canonicalPath(dc.opts.Root)
	if err != nil {
		d.removeTree(ctx, h)
		return stopWith(DrainStoreError, fmt.Errorf("canonicalize ci root: %w", err))
	}
	joined, ok, err := joinFlight(ctx, flight, root, dc.opts, profileDigest, rec.RequestedAt, drainRekey(rec, dc.envFiles), rec.Key)
	if err != nil {
		d.removeTree(ctx, h)
		if ctx.Err() != nil {
			return stopWith(DrainSignaled, context.Cause(ctx))
		}
		return stopWith(DrainJoinCheckError, fmt.Errorf("request %s: %w", rec.ID, err))
	}
	if ok {
		d.removeTree(ctx, h)
		return d.finish(rec, drainResult{State: resultState(joined.Status), Reason: ReasonJoined, Receipt: filepath.Join(d.receipts, joined.ID+".json"), Note: note}, outcomeDone)
	}
	if err := drainWriteFlight(flight, flightRecord{State: "pending"}); err != nil {
		d.removeTree(ctx, h)
		return stopWith(DrainStoreError, err)
	}
	heavy := dc.class == "heavy"
	lease, state, err := d.admit(ctx, heavy, dc)
	if lease == nil {
		d.removeTree(ctx, h)
		return d.revert(rec, admissionReason(state), note, state, err)
	}
	// The claim: the pair file first (it guards the tree), then the record.
	running, err := d.claim(h, rec, lease, note)
	if err != nil {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		return d.revert(rec, ReasonStoreError, note, DrainStoreError, err)
	}
	if ok, reason := drainRecheck(d.sched, queueNow(), heavy, dc.limits); !ok {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		return d.revert(rec, reason, note, DrainContended, errors.New(reason))
	}
	return d.execute(ctx, h, rec, running, dc, lease, flight, profileDigest, note)
}

func (d *drainer) claim(h string, rec QueueRequestRecord, lease *resourceadmission.Lease, note drainNote) (QueueRequestRecord, error) {
	if err := d.dirs.writePair(h, pairFile{ClaimID: lease.ID(), CommonDir: rec.CommonDir, RequestID: rec.ID}); err != nil {
		return QueueRequestRecord{}, storeError(err)
	}
	return d.paths.Store.markRunning(rec.ID, lease.ID(), note, queueNow())
}

func (d *drainer) completeLease(ctx context.Context, lease *resourceadmission.Lease) {
	cctx, cancel := d.cleanupContext(ctx)
	defer cancel()
	if err := lease.Complete(cctx); err != nil {
		d.warnf("complete lease %s: %v", lease.ID(), err)
	}
}

// admissionReason is the reason recorded on a request an admission failure
// returned to pending.
func admissionReason(state string) string {
	switch state {
	case DrainLoadHigh:
		return DrainLoadHigh
	case DrainQuarantineBlocked:
		return ReasonQuarantineBlocked
	case DrainSignaled:
		return ReasonSignaled
	case DrainConfigError:
		return ReasonConfigError
	default:
		return ReasonContended
	}
}

// resultState maps a receipt status to a request result.
func resultState(status string) string {
	switch status {
	case "succeeded":
		return RequestPass
	case "failed":
		return RequestFail
	default:
		return RequestUnknown
	}
}

// execute runs the request under the held lease and records the result: the
// lease is completed, or quarantined with the tree kept when the run could
// not confirm its process cleanup.
func (d *drainer) execute(ctx context.Context, h string, rec, running QueueRequestRecord, dc drainConfig, lease *resourceadmission.Lease, flight *os.File, profileDigest string, note drainNote) candidateOutcome {
	heavy := dc.class == "heavy"
	opts := dc.opts
	opts.HeldLease = &HeldLease{Lease: lease, Class: dc.class, Cores: dc.cores, Policy: d.policy}
	opts.Request = &RequestObservation{ID: rec.ID, Root: rec.Root, Head: rec.Head, Attempt: running.Attempts + 1}
	opts.Output = d.opts.Output
	if d.paths.State != "" {
		opts.StateDir, opts.lockDirectory = d.paths.State, d.paths.State
	}
	runCtx, fired := drainWatchdog(ctx, d.sched, heavy, dc.limits)
	report, runErr := drainRun(runCtx, opts)
	d.doc.Processed.Ran++
	quarantined := report.CleanupUncertain
	if quarantined {
		if err := lease.Quarantine(); err != nil {
			d.warnf("quarantine lease %s: %v", lease.ID(), err)
		}
	} else {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
	}
	signaled := ctx.Err() != nil
	_, busy := errors.AsType[*BusyError](runErr)
	beforeSteps := len(report.Steps) == 0
	var out candidateOutcome
	switch {
	case busy:
		out = d.revert(rec, ReasonContended, note, DrainContended, runErr)
	case beforeSteps && signaled:
		out = d.revert(rec, ReasonSignaled, note, DrainSignaled, context.Cause(ctx))
	case beforeSteps && fired():
		out = d.revert(rec, ReasonContended, note, DrainContended, errors.New("the watchdog ended the run before its first step"))
	default:
		out = d.finish(rec, d.runResult(report, runErr, note), outcomeRan)
		if out.kind == outcomeHeld {
			out.kind = outcomeRan
		}
	}
	// Only a finished verdict on the keyed commit is offered to waiters.
	if report.ID != "" && joinableStatus(report.Status) && strings.EqualFold(report.Attestation.Commit, rec.Head) {
		record := flightRecord{State: "done", Receipt: filepath.Join(d.receipts, report.ID+".json"), Profile: profileDigest}
		if err := drainWriteFlight(flight, record); err != nil {
			d.warnf("%v; waiting requests will run the profile themselves", err)
		}
	}
	switch {
	case out.kind == outcomeStop && out.state == DrainStoreError:
		return out
	case signaled:
		return stopWith(DrainSignaled, context.Cause(ctx))
	case quarantined:
		return stopWith(DrainSelfQuarantined, fmt.Errorf("request %s: the run's process cleanup was not confirmed; lease %s is quarantined and %s is kept", rec.ID, lease.ID(), d.dirs.treePath(h)))
	}
	return out
}

// runResult is the result a run records: pass or fail for a verdict, unknown
// otherwise, always counted. A run that wrote no receipt records its error as
// the reason and no receipt path.
func (d *drainer) runResult(report Report, runErr error, note drainNote) drainResult {
	res := drainResult{State: resultState(report.Status), Counted: true, Note: note}
	if report.ID != "" {
		path := filepath.Join(d.receipts, report.ID+".json")
		if _, err := os.Stat(path); err == nil {
			res.Receipt = path
		}
	}
	switch {
	case res.Receipt == "" && runErr != nil:
		res.Reason = runErr.Error()
	case res.State == RequestUnknown:
		res.Reason = report.Status
	}
	return res
}

// admit takes the queue-pool lease («입장»). In an open window it is one
// Acquire bounded by W. Elsewhere each attempt first checks swap, load and
// the window, waits at most try_wait and pauses retry_interval before the
// next, until W has passed since the first.
func (d *drainer) admit(ctx context.Context, heavy bool, dc drainConfig) (*resourceadmission.Lease, string, error) {
	w := drainWaitLimit(d.sched, dc.limits)
	share := resourceadmission.Share{Pool: resourceadmission.QueuePool, Cores: dc.cores}
	acquire := func(limit time.Duration) (*resourceadmission.Lease, error) {
		actx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		return drainAcquire(actx, d.paths.Claims, d.policy, d.digest, dc.class, "background", share)
	}
	if d.sched.ModeAt(queueNow()) == modeOpen {
		lease, err := acquire(w)
		if err != nil {
			state, _ := admissionFailure(ctx, err)
			return nil, state, err
		}
		return lease, "", nil
	}
	first := queueNow()
	for {
		now, host := queueNow(), sampleHost()
		if hostOverloaded(d.sched, now, host) {
			return nil, DrainLoadHigh, errors.New("host swap or load reached the schedule limit while waiting for admission")
		}
		ok, reason, err := drainPick(d.sched, now, heavy, dc.limits, host)
		if err != nil {
			return nil, DrainConfigError, err
		}
		if !ok {
			return nil, DrainContended, errors.New(reason)
		}
		lease, err := acquire(d.sched.TryWaitPeriod())
		if err == nil {
			return lease, "", nil
		}
		state, retry := admissionFailure(ctx, err)
		if !retry {
			return nil, state, err
		}
		if queueNow().Sub(first) >= w {
			return nil, DrainContended, fmt.Errorf("no admission within %s: %w", w, err)
		}
		select {
		case <-ctx.Done():
			return nil, DrainSignaled, context.Cause(ctx)
		case <-time.After(d.sched.RetryPeriod()):
		}
		if queueNow().Sub(first) >= w {
			return nil, DrainContended, fmt.Errorf("no admission within %s: %w", w, err)
		}
	}
}

// admissionFailure classifies an admission error: the stop state and whether
// a later attempt may succeed. A deadline and a policy that differs from the
// state another lease holds are contention.
func admissionFailure(ctx context.Context, err error) (string, bool) {
	if ctx.Err() != nil {
		return DrainSignaled, false
	}
	if _, ok := errors.AsType[*resourceadmission.QuarantineBlockedError](err); ok {
		return DrainQuarantineBlocked, false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, resourceadmission.ErrPolicyMismatch) {
		return DrainContended, true
	}
	return DrainConfigError, false
}
