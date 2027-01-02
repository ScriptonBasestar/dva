package cirun

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/dockerprobe"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

const reasonDockerUnavailable = "docker_unavailable"

const reasonTimeoutBackoff = "timeout_backoff"

// A profile deadline consumed its entire execution budget. Leave room for
// other queued work before trying the same input again, even across drains.
// Use the stored requeue instant, never the time of a subsequent hold.
func (rec QueueRequestRecord) timeoutRetryAt(now time.Time) time.Time {
	if rec.State != RequestPending || rec.Reason != "timed_out" || rec.Attempts < 1 ||
		rec.RetryQueuedAt.IsZero() || rec.RetryQueuedAt.After(now) || rec.Fresh || rec.protected() ||
		(rec.LiveJoins != nil && *rec.LiveJoins > 0) {
		return time.Time{}
	}
	limit, err := time.ParseDuration(rec.EffectiveEstimate().Timeout)
	if err != nil || limit <= 0 {
		return time.Time{}
	}
	if rec.Attempts == 1 {
		limit /= 2
	}
	return rec.RetryQueuedAt.Add(limit)
}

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
	kind        outcomeKind
	state       string
	err         error
	retryIdle   bool
	refreshIdle bool
}

// Only an unclaimed admission timeout or a measured CPU dip can request a new observation.
// A changed policy, a failed store operation or a started job must stop the turn.
func unclaimedAdmission(state string, err error) candidateOutcome {
	out := stopWith(state, err)
	out.refreshIdle = !errors.Is(err, resourceadmission.ErrPolicyMismatch) &&
		(state == DrainContended && errors.Is(err, context.DeadlineExceeded) ||
			state == DrainLoadHigh && errors.Is(err, errIdleBusy))
	return out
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
	// A synchronous child shares the still-live guard. Only its owner may
	// request normal removal after completing the lease.
	if d.stageLease != nil {
		d.stageTree = h
		return
	}
	cctx, cancel := d.cleanupContext(ctx)
	defer cancel()
	if reason := d.dirs.removeTree(cctx, h); reason != "" {
		d.retain(DrainRetained{Path: d.dirs.treePath(h), Reason: reason})
	}
}

// hold records a decision that leaves the request pending.
func (d *drainer) hold(rec QueueRequestRecord, reason string, note drainNote) candidateOutcome {
	if err := d.paths.Store.noteAttempt(rec.ID, reason, note, queueNow()); err != nil {
		if errors.Is(err, ErrRequestCancelled) {
			return candidateOutcome{kind: outcomeDone}
		}
		return stopWith(DrainStoreError, err)
	}
	if d.side {
		d.lightHold = QueueReasonGroup(reason)
	}
	d.doc.Processed.Held++
	if d.activeIdle != nil {
		d.doc.IdleCandidateReason = QueueReasonGroup(reason)
	}
	if d.doc.HoldReasons == nil {
		d.doc.HoldReasons = make(map[string]int)
	}
	d.doc.HoldReasons[QueueReasonGroup(reason)]++
	return candidateOutcome{kind: outcomeHeld, retryIdle: reason == ReasonFlightBusy || reason == ReasonWorktreeRetained || reason == reasonDockerUnavailable}
}

// finish records a result. An unknown result under max_attempts is pending
// again and held from this drain.
func (d *drainer) finish(rec QueueRequestRecord, res drainResult, kind outcomeKind) candidateOutcome {
	updated, err := d.paths.Store.recordResult(rec.ID, res, d.sched.MaxAttempts, queueNow())
	if err != nil {
		if errors.Is(err, ErrRequestCancelled) {
			return candidateOutcome{kind: outcomeDone}
		}
		return stopWith(DrainStoreError, err)
	}
	switch {
	case res.Reason == ReasonJoined && updated.State != RequestPending:
		d.doc.Processed.Joined++
	case res.State == RequestSkipped:
		d.doc.Processed.Skipped++
	}
	if updated.State == RequestPending {
		if d.activeIdle != nil {
			d.doc.IdleCandidateReason = QueueReasonGroup(res.Reason)
		}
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
	if errors.Is(cause, ErrRequestCancelled) {
		return candidateOutcome{kind: outcomeDone}
	}
	if err := d.paths.Store.revertPending(rec.ID, reason, note, queueNow()); err != nil {
		if errors.Is(err, ErrRequestCancelled) {
			return candidateOutcome{kind: outcomeDone}
		}
		return stopWith(DrainStoreError, errors.Join(cause, err))
	}
	return stopWith(state, cause)
}

// EffectiveEstimate prefers the pinned checkout observed by drain over intake.
func (rec QueueRequestRecord) EffectiveEstimate() RequestEstimate {
	if rec.DrainEstimate != nil {
		return *rec.DrainEstimate
	}
	return rec.Estimate
}

const idleBusyReason = "CPU idle below recovery threshold"

func (d *drainer) holdIdleBusy(rec QueueRequestRecord, note drainNote, err error) candidateOutcome {
	note.Detail, note.preclaimHold = err.Error(), holdCPULoad
	out := d.hold(rec, idleBusyReason, note)
	out.refreshIdle = out.kind == outcomeHeld
	return out
}

// Bound each selection batch rather than dropping the unvisited tail.
// An idle proof always uses its own live sample, never the batch sample.
const filterSampleLifetime = 2 * time.Minute

func (d *drainer) filterSample(ctx context.Context) HostSample {
	if d.activeIdle != nil {
		return d.candidateHost(ctx)
	}
	if age := queueNow().Sub(d.filterSampleAt); age < 0 || age >= filterSampleLifetime {
		d.setFilterHost(d.liveSample(ctx))
	}
	return d.host
}

func (d *drainer) setFilterHost(host HostSample) {
	d.host = host
	d.filterSampleAt = queueNow()
	d.focusHold = GateDecision{}
}

// In async focus there is no per-job boundary for heavy work. Only a
// resource refusal is common to the batch. Never share an allowance or an
// idle candidate's proof, and keep malformed estimates on the checkout path.
func (d *drainer) filterPick(now time.Time, heavy bool, limits ProfileLimits, host HostSample) (drainDecision, error) {
	if !heavy || d.activeIdle != nil {
		return d.pick(now, heavy, limits, host)
	}
	mode := d.sched.ModeAt(now)
	if !d.sched.focusAdmission(mode) {
		// Let Gate check each deadline first. Share only a negative pressure
		// probe on the same batch sample. Never memoize a grant.
		if probe := host.pressureReason; probe != nil && pressureSupported() {
			host.pressureReason = func() string {
				if h := d.focusHold; h.Mode == mode && h.preclaimHold == holdPressure {
					return h.Reason
				}
				reason := probe()
				if reason != "" {
					d.focusHold = GateDecision{Mode: mode, Reason: reason, preclaimHold: holdPressure}
				}
				return reason
			}
		}
		return d.pick(now, heavy, limits, host)
	}
	if d.focusHold.Mode != mode {
		d.focusHold = GateDecision{}
	}
	if h := d.focusHold; h.preclaimHold != "" {
		if _, err := d.sched.EffectiveLimit(limits); err != nil {
			return drainDecision{}, err
		}
		return drainDecision{Reason: h.Reason, preclaimHold: h.preclaimHold}, nil
	}
	pick, err := d.pick(now, heavy, limits, host)
	if err == nil && !pick.Start && resourcePreclaimHold(pick.preclaimHold) {
		d.focusHold = GateDecision{Mode: mode, Reason: pick.Reason, preclaimHold: pick.preclaimHold}
	}
	return pick, err
}

// candidate is «drain 한 번» 4.0–4.4 for one pending request.
func (d *drainer) candidate(ctx context.Context, rec QueueRequestRecord) candidateOutcome {
	if why := d.yieldReason(); why != nil {
		return stopWith(DrainDeferred, why)
	}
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
	if now := queueNow(); rec.timeoutRetryAt(now).After(now) {
		return d.hold(rec, reasonTimeoutBackoff, note)
	}
	// The filter: the record's values decide without a tree, except a heavy
	// exceeds_window, which 4.3 decides from the head.
	est := rec.EffectiveEstimate()
	filterHost := d.filterSample(ctx)
	if d.activeIdle != nil {
		if errors.Is(filterHost.Err, errIdleBusy) {
			return d.holdIdleBusy(rec, note, filterHost.Err)
		}
		if errors.Is(filterHost.Err, errIdleProofTTL) {
			return stopWith(DrainLoadHigh, filterHost.Err)
		}
	}
	if limits, err := estimateLimits(est); rec.FederationScope == "" && err == nil && est.Timeout != "" && est.WaitTimeout != "" {
		heavy := est.Class == "heavy"
		if now := queueNow(); !drainExceedsWindow(d.sched, now, heavy, limits) {
			if pick, err := d.filterPick(now, heavy, limits, filterHost); err == nil && !pick.Start {
				note.Detail, note.preclaimHold = pick.Detail, pick.preclaimHold
				return d.hold(rec, pick.Reason, note)
			}
		}
	}
	// A busy flight can only defer work. Never use this probe to join a
	// result: flight still locks and validates all resolved inputs below.
	if probe, err := tryFlight(d.state, rec.Key); err == nil {
		releaseLock(probe)
	} else if lockContended(err) {
		return d.hold(rec, ReasonFlightBusy, note)
	}
	if rec.Attempts > 0 && rec.Receipt != "" {
		if prior, err := readResultReceipt(d.receipts, rec.Receipt); err == nil {
			note.prior = &prior
		}
	}
	if reason := d.diskHold(rec, note.priorReport()); reason != "" {
		note.Detail, note.preclaimHold = reason, holdPressure
		return d.hold(rec, reason, note)
	}
	// 4.1: the work tree.
	if err := d.dirs.writePair(h, pairFile{CommonDir: rec.CommonDir, RequestID: rec.ID}); err != nil {
		return stopWith(DrainStoreError, err)
	}
	if !reachable(ctx, rec.CommonDir, rec.Head) {
		return d.skipTree(ctx, h, rec, ReasonUnreachable, note, fmt.Errorf("common directory %s or head %s is not reachable", rec.CommonDir, rec.Head))
	}
	inputs, inputErr := queuedInputs(ctx, rec)
	if inputErr != nil {
		note.Detail = inputErr.Error()
		return d.skipTree(ctx, h, rec, ReasonConfigError, note, inputErr)
	}
	if d.side && inputs != nil {
		d.removeTree(ctx, h)
		return d.hold(rec, ReasonContended, note)
	}
	if inputs != nil {
		note.inputs = inputs
		if err := d.dirs.writePair(h, pairFile{CommonDir: rec.CommonDir, RequestID: rec.ID, Nested: true}); err != nil {
			return stopWith(DrainStoreError, err)
		}
		if err := os.Mkdir(tree, 0700); err != nil {
			return stopWith(DrainStoreError, err)
		}
		tree = filepath.Join(tree, ".source")
	}
	if err := d.dirs.checkout(ctx, rec, tree, inputs != nil); err != nil {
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
	if d.side && (dc.class != "light" || dc.cores > 2 || dc.limits.Timeout > shortLightLimit || len(dc.opts.Profile.Locks) > 0) {
		d.removeTree(ctx, h)
		return d.hold(rec, ReasonContended, note)
	}
	if rec.FederationScope != "" {
		if out, done := d.observeFederation(ctx, h, rec, &dc, note); done {
			return out
		}
	}
	// 4.3: the window from the head values, at this time.
	heavy := dc.class == "heavy"
	if !heavy && d.activeIdle != nil {
		d.removeTree(ctx, h)
		return d.hold(rec, "class changed during idle recovery", note)
	}
	fresh := d.candidateHost(ctx)
	if errors.Is(fresh.Err, errIdleBusy) {
		d.removeTree(ctx, h)
		return d.holdIdleBusy(rec, note, fresh.Err)
	}
	if errors.Is(fresh.Err, errIdleProofTTL) {
		d.removeTree(ctx, h)
		return stopWith(DrainLoadHigh, fresh.Err)
	}
	now := queueNow()
	if drainExceedsWindow(d.sched, now, heavy, dc.limits) {
		return d.skipTree(ctx, h, rec, ReasonExceedsWindow, note, fmt.Errorf("the heavy job's limits never fit before a focus window in the next %s", drainHorizon))
	}
	pick, err := d.pick(now, heavy, dc.limits, fresh)
	if err != nil {
		return d.skipTree(ctx, h, rec, ReasonConfigError, note, err)
	}
	if !pick.Start {
		// A live refusal supersedes the turn's earlier clearance. Let the
		// remaining estimates use this sample before paying for more trees,
		// and let recovery see the hold. Never share a candidate's idle proof.
		if d.activeIdle == nil && resourcePreclaimHold(pick.preclaimHold) {
			d.setFilterHost(fresh)
		}
		d.removeTree(ctx, h)
		note.Detail, note.preclaimHold = pick.Detail, pick.preclaimHold
		return d.hold(rec, pick.Reason, note)
	}
	if rec.ID == d.backfill.id && d.backfill.id != "" && !d.backfill.fits(now, dc.class, pick.Remaining) {
		d.removeTree(ctx, h)
		return d.hold(rec, ReasonContended, note)
	}
	return d.flight(ctx, h, rec, dc, note, pick)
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

// A synchronous receipt has no binding to this queue ID. A profile-bound
// request can inherit predecessors until claim, even after the
// drain snapshot. Decide from immutable intent, never from a stale list of
// predecessors. Isolated siblings also need a dedicated execution.
func (r QueueRequestRecord) canJoinFlight(note drainNote) bool {
	return r.FederationScope == "" && note.inputs == nil && !r.needsBoundReceipt()
}

// flight is 4.4: the flight lock, the join decision, admission, the claim,
// the run and its result.
func (d *drainer) flight(ctx context.Context, h string, rec QueueRequestRecord, dc drainConfig, note drainNote, pick drainDecision) candidateOutcome {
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
	var joined Report
	var ok bool
	if rec.canJoinFlight(note) {
		joined, ok, err = joinFlight(ctx, flight, root, dc.opts, profileDigest, rec.RequestedAt, drainRekey(rec, dc.envFiles), rec.Key)
	}
	if err != nil {
		d.removeTree(ctx, h)
		if ctx.Err() != nil {
			return stopWith(DrainSignaled, context.Cause(ctx))
		}
		return stopWith(DrainJoinCheckError, fmt.Errorf("request %s: %w", rec.ID, err))
	}
	if ok {
		d.removeTree(ctx, h)
		res := drainResult{State: resultState(joined.Status), Reason: ReasonJoined, Receipt: filepath.Join(d.receipts, joined.ID+".json"), Note: note}
		if len(dc.opts.Profile.QueueJUnit) > 0 {
			res.JUnit = &QueueJUnitEvidence{Status: "joined"}
		}
		return d.finish(rec, res, outcomeDone)
	}
	// An existing receipt needs no daemon. Only probe the host when about to
	// start new work, before writing a flight or reserving any capacity.
	if dc.opts.Profile.QueueRequiresDocker && (d.dockerUnavailable || !dockerprobe.Reachable(ctx, nil)) {
		d.removeTree(ctx, h)
		if ctx.Err() != nil {
			return stopWith(DrainSignaled, context.Cause(ctx))
		}
		d.dockerUnavailable = true
		d.excluded[rec.ID] = true
		return d.hold(rec, reasonDockerUnavailable, note)
	}
	if why := d.yieldReason(); why != nil {
		d.removeTree(ctx, h)
		return stopWith(DrainDeferred, why)
	}
	if !d.runFits(pick.Remaining) {
		d.removeTree(ctx, h)
		return d.hold(rec, reasonYieldFit, note)
	}
	if err := drainWriteFlight(flight, flightRecord{State: "pending"}); err != nil {
		d.removeTree(ctx, h)
		return stopWith(DrainStoreError, err)
	}
	heavy := dc.class == "heavy"
	short := d.backfill.id != "" && rec.ID == d.backfill.id
	admissionCtx := ctx
	if short {
		var cancel context.CancelFunc
		budget := time.Second
		if d.companionOf != "" && d.selectCtx != nil {
			budget = 15 * time.Second
		}
		admissionCtx, cancel = context.WithTimeout(ctx, min(budget, d.backfill.until.Sub(queueNow())-pick.Remaining))
		if d.companionOf != "" && d.selectCtx != nil {
			stop := context.AfterFunc(d.selectCtx, cancel)
			defer stop()
		}
		defer cancel()
	}
	if dc.class == "light" {
		reason, critical := pressureProbe(admissionCtx)
		if d.side && (critical || reason != "" || d.companionStopped()) {
			d.removeTree(ctx, h)
			return d.hold(rec, ReasonContended, note)
		}
		if d.warning != nil && (critical || (reason != "" && reason != memoryWarning)) {
			d.warning = nil
			d.removeTree(ctx, h)
			return d.hold(rec, "swap at or above limit: "+reason, note)
		}
		dc.limitedLight = d.warning != nil || (!critical && reason == memoryWarning)
	}
	if note.inputs == nil {
		d.reserveLight(rec, &dc)
	}
	if d.side && dc.limitedLight {
		d.removeTree(ctx, h)
		return d.hold(rec, ReasonContended, note)
	}
	lease, state, err := d.admit(admissionCtx, heavy, dc, pick, rec)
	if short && ctx.Err() == nil && ((lease == nil && (errors.Is(err, context.DeadlineExceeded) || d.companionStopped())) || (lease != nil && !d.backfill.fits(queueNow(), dc.class, pick.Remaining))) {
		if lease != nil {
			d.completeLease(ctx, lease)
		}
		d.removeTree(ctx, h)
		return d.hold(rec, ReasonContended, note)
	}
	if lease == nil {
		d.removeTree(ctx, h)
		if err != nil {
			note.Detail = err.Error()
		}
		reason := admissionReason(state)
		if state == DrainLoadHigh && errors.Is(err, errIdleBusy) {
			reason, note.preclaimHold = idleBusyReason, holdCPULoad
		}
		if noteErr := d.paths.Store.noteUnclaimed(rec.ID, reason, note, queueNow()); noteErr != nil {
			if errors.Is(noteErr, ErrRequestCancelled) {
				return candidateOutcome{kind: outcomeDone}
			}
			return stopWith(DrainStoreError, errors.Join(err, noteErr))
		}
		return unclaimedAdmission(state, err)
	}
	if why := d.yieldReason(); why != nil {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		return stopWith(DrainDeferred, why)
	}
	if d.companionStopped() {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		return d.hold(rec, ReasonContended, note)
	}
	// The claim: the pair file first (it guards the tree), then the record.
	running, err := d.claim(h, rec, lease, note)
	if err != nil {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		if errors.Is(err, ErrRequestCancelled) {
			return candidateOutcome{kind: outcomeDone}
		}
		return stopWith(DrainStoreError, err)
	}
	// The re-check: the run starts now, so only R is left. A refusal returns
	// the request as contended (the window) or load_high (the host).
	host := d.candidateHost(ctx)
	if errors.Is(host.Err, errIdleProofTTL) {
		released := d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		note.Detail = host.Err.Error()
		if !released {
			return d.revert(rec, admissionReason(DrainLoadHigh), note, DrainLoadHigh, errors.New("idle proof expired and lease release failed"))
		}
		return d.revert(rec, admissionReason(DrainLoadHigh), note, DrainLoadHigh, host.Err)
	}
	host.stableWarning = host.stableWarning && dc.class == "light" && dc.limitedLight
	host.stableSwap = host.stableSwap && heavy
	if state, reason := drainRefusal(d.sched, queueNow(), heavy, pick.Remaining, host, pick.shortLight); state != "" {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		note.Detail = reason
		return d.revert(rec, admissionReason(state), note, state, fmt.Errorf("re-check after admission: %s", reason))
	}
	if why := d.yieldReason(); why != nil {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		note.Detail = why.Error()
		reason := "yield_at"
		if errors.Is(why, errWorkerChanged) {
			reason = "worker_changed"
		}
		return d.revert(rec, reason, note, DrainDeferred, why)
	}
	if !d.runFits(pick.Remaining) {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		note.Detail = "execution and grace no longer fit before yield_at"
		return d.revert(rec, reasonYieldFit, note, DrainDeferred, errors.New(note.Detail))
	}
	if short && !d.backfill.fits(queueNow(), dc.class, pick.Remaining) {
		d.completeLease(ctx, lease)
		d.removeTree(ctx, h)
		note.Detail = "short turn expired before execution"
		return d.revert(rec, ReasonContended, note, DrainContended, errors.New(note.Detail))
	}
	if d.companionOf != "" {
		reason, critical := pressureProbe(ctx)
		now := queueNow()
		if critical || reason != "" || !d.sched.permitsCompanion(now, host) {
			d.completeLease(ctx, lease)
			d.removeTree(ctx, h)
			return d.revert(rec, DrainLoadHigh, note, DrainLoadHigh, errDeviceHeld)
		}
	}
	if d.stageLease != nil {
		if err := d.checkStage(ctx, dc); err != nil {
			d.removeTree(ctx, h)
			return d.revert(rec, ReasonContended, note, DrainContended, err)
		}
	}
	if d.activeIdle != nil {
		d.doc.IdleHeavyRequest = rec.ID
	}
	if host.stableWarning {
		d.doc.WarningLightRequest = rec.ID
	}
	if host.stableSwap && d.activeIdle == nil && host.SwapUsed >= d.sched.Load.MaxSwapUsedBytes {
		d.doc.SwapHeavyRequest = rec.ID
	}
	d.warning, d.calm = nil, nil
	return d.execute(ctx, h, rec, running, dc, lease, flight, profileDigest, note)
}

func (d *drainer) claim(h string, rec QueueRequestRecord, lease *resourceadmission.Lease, note drainNote) (QueueRequestRecord, error) {
	if err := d.dirs.writePair(h, pairFile{ClaimID: lease.ID(), CommonDir: rec.CommonDir, RequestID: rec.ID, Nested: note.inputs != nil}); err != nil {
		return QueueRequestRecord{}, storeError(err)
	}
	return d.paths.Store.markRunning(rec.ID, lease.ID(), note, queueNow())
}

func (d *drainer) completeLease(ctx context.Context, lease *resourceadmission.Lease) bool {
	if d.stageLease != nil && lease == d.stageLease {
		return true
	}
	cctx, cancel := d.cleanupContext(ctx)
	defer cancel()
	if err := lease.Complete(cctx); err != nil {
		d.warnf("complete lease %s: %v", lease.ID(), err)
		return false
	}
	return true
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

// detachedExecution checks DVA's own dependencies, including the Git common
// directory. The main checkout can contain it even for a detached drain tree.
func (d *drainer) detachedExecution(rec QueueRequestRecord, root string, note drainNote) bool {
	if len(rec.EnvFiles) != 0 || note.inputs != nil || !filepath.IsAbs(rec.Top) || !filepath.IsAbs(rec.Root) {
		return false
	}
	if inside, err := pathInside(rec.Top, rec.Root); err != nil || !inside {
		return false
	}
	paths := []string{root, rec.CommonDir, d.paths.Drain, d.paths.Store.Dir, d.paths.Claims, d.state, d.opts.PolicyPath}
	schedule := d.opts.SchedulePath
	if schedule == "" {
		schedule = os.Getenv(ScheduleEnv)
	}
	paths = append(paths, schedule)
	if rec.FederationScope != "" {
		paths = append(paths, sharingPath())
	}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			return false
		}
		resolved, err := canonicalPath(path)
		// Even if the final target is outside, a symlink in the requester
		// could disappear before a nested command reopens the original path.
		if err != nil || resolved != path {
			return false
		}
		if inside, err := pathInside(rec.Top, resolved); err != nil || inside {
			return false
		}
		if inside, err := pathInside(resolved, rec.Top); err != nil || inside {
			return false
		}
	}
	return true
}

// execute runs the request under the held lease and records the result: the
// lease is completed, or quarantined with the tree kept when the run could
// not confirm its process cleanup.
func (d *drainer) execute(ctx context.Context, h string, rec, running QueueRequestRecord, dc drainConfig, lease *resourceadmission.Lease, flight *os.File, profileDigest string, note drainNote) candidateOutcome {
	heavy := dc.class == "heavy"
	opts := dc.opts
	if note.inputs != nil {
		opts.prepareSiblings = func(ctx context.Context) error {
			return note.inputs.materialize(ctx, rec.CommonDir, d.dirs.treePath(h))
		}
	}
	opts.HeldLease = &HeldLease{origin: queueResourceOrigin(rec), Lease: lease, Class: dc.class, Cores: dc.cores, Policy: d.policy}
	if d.stageLease != nil || d.companionOf != "" {
		opts.HeldLease.WorkerCap = 1
	}
	if dc.limitedLight {
		opts.HeldLease.limitedLight = true
		opts.HeldLease.WorkerCap = 1
	}
	if heavy && (d.activeIdle != nil || d.sched.ModeAt(queueNow()) == modeFocus) {
		opts.HeldLease.WorkerCap = d.sched.FocusHeavyWorkers
	}
	opts.Request = &RequestObservation{
		ID: rec.ID, Root: rec.Root, Head: rec.Head, Base: rec.Base, Attempt: running.Attempts + 1,
		DetachedExecution: d.detachedExecution(rec, opts.Root, note),
	}
	opts.Output = d.opts.Output
	if d.paths.State != "" {
		opts.StateDir, opts.lockDirectory = d.paths.State, d.paths.State
	}
	// A step's own admission `dva ci` finds the policy this drain used, even
	// when the drain had it only from --policy («그 밖»).
	opts.Env = setCIEnvironment(opts.Env, "DVA_RESOURCE_POLICY", d.opts.PolicyPath)
	if rec.FederationScope == "" && rec.Executor == "" && note.inputs == nil && !opts.Fresh {
		opts.Request.RetryKey = retryKey(rec, opts, profileDigest)
		if interruptedAttempt(rec) {
			opts.previousAttempt = note.prior
		}
	}
	var slot *checkoutSlot
	if !rec.Fresh && note.inputs == nil {
		slot = d.dirs.slot(ctx, rec)
		slot.snapshot(d.dirs.treePath(h))
	}
	restored := false
	cache := d.dirs.cargoSlot(h, rec, opts, running.LeaseClaim)
	if cache != nil && opts.previousAttempt != nil && opts.previousAttempt.Request != nil && opts.previousAttempt.Request.RetryKey == opts.Request.RetryKey && opts.previousAttempt.Request.ID == rec.ID && opts.previousAttempt.Request.Attempt == rec.Attempts {
		restored = cache.restore()
	}
	if !restored && opts.previousAttempt != nil {
		d.dropRetryCache(rec, *opts.previousAttempt)
	}
	if pressureSupported() {
		free, err := queueSpace(d.dirs.Worktrees)
		opts.Request.DiskFreeBefore = free
		if need := retrySpace(rec, note.priorReport(), restored); err != nil || free < need {
			if d.completeLease(ctx, lease) && restored && d.stageLease == nil {
				cache.park(d.dirs, h, running)
				defer d.sweepCargoSlots()
			}
			d.removeTree(ctx, h)
			note.Detail = fmt.Sprintf("queue disk space recheck: %d MiB available, %d MiB required", free>>20, need>>20)
			if err != nil {
				note.Detail = err.Error()
			}
			return d.revert(rec, DrainLoadHigh, note, DrainLoadHigh, errDeviceHeld)
		}
	}
	capture := prepareJUnit(opts.Root, opts.Profile.QueueJUnit)
	// Share host shutdown and window boundaries, never the independent
	// request's supersession signal.
	hostCtx, watch := drainWatchdog(ctx, d.sched, heavy)
	runCtx := hostCtx
	stopInterrupt := func() {}
	if running.QueuePurpose == "optional" && running.replacementEnabled() && running.LiveJoins != nil && *running.LiveJoins == 0 {
		runCtx, stopInterrupt = watchQueueInterrupt(runCtx, d.paths.Store, rec.ID, running.LeaseClaim)
	}
	report, runErr := dc.shared.run(runCtx, opts, func() (Report, error) {
		if note.inputs != nil {
			return drainRun(runCtx, opts)
		}
		staged := d.stageContext(runCtx, hostCtx, rec, dc, lease)
		return d.alongside(runCtx, hostCtx, rec, dc, lease.ID(), func() (Report, error) { return drainRun(staged, opts) })
	})
	interruptCause := context.Cause(runCtx)
	stopInterrupt()
	watch.stop()
	// The watchdog can fire after the run returned and before stop: a cut
	// counts only when the run did not settle on its own result.
	fired, firedMode := watch.result()
	fired = fired && !drainRunSettled(report)
	quarantined := report.CleanupUncertain
	var evidence *QueueJUnitEvidence
	if capture != nil && stepStarted(report) && (report.Status == "succeeded" || report.Status == "failed") && !fired {
		evidence = capture.collect(d.paths.Store, rec.ID, report, opts.Request.Attempt)
		if evidence.Status != "stored" {
			d.warnf("request %s: JUnit evidence %s", rec.ID, evidence.Status)
		}
	}
	if quarantined {
		if d.stageLease != nil {
			d.stageUncertain = true
		} else if err := lease.Quarantine(); err != nil {
			d.warnf("quarantine lease %s: %v", lease.ID(), err)
		}
	} else {
		if d.completeLease(ctx, lease) && d.stageLease == nil {
			if runErr == nil && report.Status == "succeeded" && interruptCause == nil && ctx.Err() == nil {
				d.dirs.recycle(h, rec, running.LeaseClaim, slot)
			} else if cache != nil && provisionalCargo(report, restored) {
				// The store decides whether this interruption retries. Preserve
				// the target through checkout removal, then reconcile after
				// finish/revert, including watchdog and supersession races.
				cache.park(d.dirs, h, running)
				defer d.sweepCargoSlots()
			}
		}
		d.removeTree(ctx, h)
		if d.stageLease == nil && d.stageTree != "" {
			d.removeTree(ctx, d.stageTree)
			d.stageTree = ""
		}
	}
	if errors.Is(runErr, errPublication) && !quarantined {
		note.Detail = runErr.Error()
		return d.revert(rec, ReasonFlightBusy, note, DrainJoinCheckError, runErr)
	}
	signaled := ctx.Err() != nil
	_, busy := errors.AsType[*BusyError](runErr)
	beforeSteps := !stepStarted(report)
	// A changed host sample before the first step is a scheduling hold,
	// not a failed attempt. Preserve interruption and quarantine precedence.
	deviceHeld := beforeSteps && !quarantined && interruptCause == nil && errors.Is(runErr, errDeviceHeld)
	if !deviceHeld {
		d.doc.Processed.Ran++
	}
	var out candidateOutcome
	switch {
	case errors.Is(interruptCause, errUrgentYield) && !quarantined && !drainRunSettled(report) && !signaled && !fired:
		return d.revert(rec, "deferred_for_urgent", note, DrainDeferred, nil)
	case errors.Is(interruptCause, errSupersededRunning) && !quarantined && !drainRunSettled(report):
		res := d.runResult(report, runErr, note)
		res.State, res.Reason, res.Counted = RequestCancelled, "superseded", true
		out = d.finish(rec, res, outcomeRan)
	case errors.Is(interruptCause, errInterruptCheck):
		res := d.runResult(report, runErr, note)
		res.State, res.Reason, res.Counted = RequestUnknown, "interrupt_check_failed", true
		out = d.finish(rec, res, outcomeRan)
	case errors.Is(runErr, errRemoteBusy):
		return d.revert(rec, ReasonFlightBusy, note, DrainDeferred, runErr)
	case busy:
		out = d.revert(rec, ReasonContended, note, DrainContended, runErr)
	case beforeSteps && signaled:
		out = d.revert(rec, ReasonSignaled, note, DrainSignaled, context.Cause(ctx))
	case beforeSteps && fired:
		note.Mode = firedMode
		out = d.revert(rec, ReasonContended, note, DrainContended, errors.New("the watchdog ended the run at the focus window before its first step"))
	case deviceHeld:
		note.Detail = runErr.Error()
		out = d.revert(rec, DrainLoadHigh, note, DrainLoadHigh, runErr)
	case fired && !signaled:
		// Cut at B after a step started: a run across the focus boundary,
		// counted, whatever the receipt says.
		res := d.runResult(report, runErr, note)
		res.State, res.Reason, res.Counted = RequestUnknown, ReasonWindowBoundary, true
		res.Note.Mode = firedMode
		res.Note.Detail = errWindowBoundary.Error()
		out = d.finish(rec, res, outcomeRan)
		if out.kind == outcomeHeld {
			out.kind = outcomeRan
		}
	default:
		res := d.runResult(report, runErr, note)
		res.JUnit = evidence
		out = d.finish(rec, res, outcomeRan)
		if out.kind == outcomeHeld {
			out.kind = outcomeRan
		}
	}
	// Only a finished verdict on the keyed commit is offered to waiters.
	if note.inputs == nil && report.ID != "" && joinableStatus(report.Status) && strings.EqualFold(report.Attestation.Commit, rec.Head) {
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

// drainRunSettled reports whether the run ended on its own result, so a
// watchdog cut that fired after the run returned is not its cause.
// succeeded, skipped and stale need every step to have finished without an
// error (stale is set only then), so the run did its work whatever the
// context said. timed_out is the profile deadline: the drain refuses an
// external DVA_DEADLINE (drainDisqualifyingEnv), and the watchdog cancels
// with a cause, which Run reports as canceled, so a timed_out run was ended
// by its own limit even when the watchdog fired before it returned. A failed run
// with an error settles canceled or timed_out when its context is done by
// then; failed is still written after a cut when the log close fails, so
// failed with a canceled step is not settled. That is cautious: Run also
// cancels sibling steps itself on fail-fast and on a checkpoint failure, so
// such a run caught by the watchdog after it returned is recorded
// window_boundary instead of fail.
func drainRunSettled(report Report) bool {
	switch report.Status {
	case "succeeded", "skipped", "stale", "timed_out":
		return true
	case "failed":
		return !slices.ContainsFunc(report.Steps, func(s StepReport) bool { return s.Status == "canceled" })
	}
	return false
}

// stepStarted reports whether any step of the report started: the report
// lists every step from the start, pending until it runs.
func stepStarted(report Report) bool {
	for _, s := range report.Steps {
		if !s.StartedAt.IsZero() {
			return true
		}
	}
	return false
}

// failedVerdict reads a failed receipt's steps: verdict when a step failed or
// timed out after its process started (a step over its limit fails the
// test), launchOnly when every failing step failed before its process
// started. Neither means no step failed: an internal error, or only
// canceled steps.
func failedVerdict(steps []StepReport) (verdict, launchOnly bool) {
	failing := 0
	for _, s := range steps {
		if s.Status != "failed" && s.Status != "timed_out" {
			continue
		}
		failing++
		if !s.LaunchFailed {
			return true, false
		}
	}
	return false, failing > 0
}

// runResult maps a run to its result («결과 대응»). succeeded is pass; failed
// is fail when a step failed after it started, unknown otherwise (reason
// launch_failed when every failing step failed to launch); skipped is skipped
// with the receipt's SkipReason, not counted; timed_out, stale and canceled
// are unknown. A run that wrote no receipt is unknown with its error as the
// reason and no receipt path. Every result but skipped is counted.
func (d *drainer) runResult(report Report, runErr error, note drainNote) drainResult {
	res := drainResult{State: RequestUnknown, Counted: true, Note: note}
	if report.ID != "" {
		path := filepath.Join(d.receipts, report.ID+".json")
		if _, err := os.Stat(path); err == nil {
			res.Receipt = path
		}
	}
	if res.Receipt == "" && runErr != nil {
		res.Reason = runErr.Error()
		return res
	}
	switch report.Status {
	case "succeeded":
		res.State = RequestPass
	case "stale":
		res.Reason = report.Status
		// Preserve the reason without copying arbitrary command output or paths
		// into the shared queue. A stale run never provides passing evidence.
		switch {
		case report.Error == "ci inputs changed during run":
			res.InputDrift = true
			res.Note.Detail = "CI inputs changed during execution; inspect generated or modified tracked and unignored files before retrying"
		case strings.HasPrefix(report.Error, "CI identity changed during execution:"):
			res.Note.Detail = "CI source identity changed during execution; inspect the checkout and comparison references before retrying"
		default:
			res.Note.Detail = "CI evidence became stale; inspect the run receipt before retrying"
		}
	case "timed_out":
		res.Reason = report.Status
		var steps, names []string
		for _, step := range report.Steps {
			if step.Status == "timed_out" {
				names = append(names, fmt.Sprintf("%q", step.Name))
				steps = append(steps, fmt.Sprintf("%q (%s)", step.Name, step.Duration.Round(time.Millisecond)))
			}
		}
		if len(steps) > 0 {
			slices.Sort(names)
			res.TimeoutSteps = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(names, "\x00"))))
			res.Note.Detail = "profile deadline; timed-out steps: " + strings.Join(steps, ", ")
		}
	case "failed":
		verdict, launchOnly := failedVerdict(report.Steps)
		switch {
		case verdict:
			res.State = RequestFail
		case launchOnly:
			res.Reason = ReasonLaunchFailed
		default:
			res.Reason = report.Status
			if runErr != nil {
				res.Note.Detail = runErr.Error()
			}
		}
	case "skipped":
		res.State, res.Counted, res.Reason = RequestSkipped, false, report.SkipReason
		if res.Reason == "" {
			res.Reason = report.Status
		}
	default:
		res.Reason = report.Status
	}
	return res
}

// admit takes the queue-pool lease («입장») within W of the pick, in the
// window the pick read: W, its deadline and the mode come from the 4.3
// decision, so time spent on the flight lock does not move them. In an open
// window ordinary work waits once until the deadline. Idle proofs in every
// window use the bounded loop below. Each attempt first
// passes Gate (a host refusal stops load_high, a window refusal contended),
// waits at most try_wait and pauses retry_interval before the next, until
// the deadline. A heavy deadline is never past B − R, so Gate's boundary
// check with the time left + R holds throughout.
func (d *drainer) admit(ctx context.Context, heavy bool, dc drainConfig, pick drainDecision, rec QueueRequestRecord) (*resourceadmission.Lease, string, error) {
	if d.stageLease != nil {
		if err := d.checkStage(ctx, dc); err != nil {
			return nil, DrainContended, err
		}
		return d.stageLease, "", nil
	}
	share := resourceadmission.Share{Origin: queueResourceOrigin(rec), QueueSince: rec.WaitStart(), CompanionOf: d.companionOf, Pool: resourceadmission.QueuePool, Cores: dc.cores, RequireIdle: dc.limitedLight || d.activeIdle != nil}
	if heavy && (d.activeIdle != nil || d.sched.ModeAt(queueNow()) == modeFocus) {
		share.WorkerCap = d.sched.FocusHeavyWorkers
	}
	acquire := func(limit time.Duration) (*resourceadmission.Lease, error) {
		actx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		return drainAcquire(actx, d.paths.Claims, d.policy, d.digest, dc.class, "background", share)
	}
	expired := func(err error) error {
		return fmt.Errorf("no admission within %s: %w", pick.Wait, err)
	}
	if pick.Mode == modeOpen && d.activeIdle == nil {
		lease, err := acquire(max(pick.Deadline.Sub(queueNow()), 0))
		if err != nil {
			state, _ := admissionFailure(ctx, err)
			if state == DrainContended {
				err = expired(err)
			}
			return nil, state, err
		}
		return lease, "", nil
	}
	for {
		host := d.candidateHost(ctx)
		if errors.Is(host.Err, errIdleProofTTL) || errors.Is(host.Err, errIdleBusy) {
			return nil, DrainLoadHigh, host.Err
		}
		now := queueNow()
		left := pick.Deadline.Sub(now)
		if left <= 0 {
			return nil, DrainContended, expired(context.DeadlineExceeded)
		}
		if state, reason := drainRefusal(d.sched, now, heavy, left+pick.Remaining, host, pick.shortLight); state != "" {
			return nil, state, fmt.Errorf("while waiting for admission: %s", reason)
		}
		if d.activeIdle != nil {
			left = min(left, time.Second)
		}
		lease, err := acquire(min(d.sched.TryWaitPeriod(), left))
		if err == nil {
			return lease, "", nil
		}
		state, retry := admissionFailure(ctx, err)
		if !retry || d.activeIdle != nil {
			return nil, state, err
		}
		if !queueNow().Before(pick.Deadline) {
			return nil, DrainContended, expired(err)
		}
		pause := d.sched.RetryPeriod()
		if d.opts.FitBeforeYield {
			pause = min(pause, pick.Deadline.Sub(queueNow()))
		}
		select {
		case <-ctx.Done():
			return nil, DrainSignaled, context.Cause(ctx)
		case <-time.After(pause):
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

// QueueReasonGroup buckets historical free-text gate observations without
// exposing host measurements or timestamps as unbounded metric keys.
func QueueReasonGroup(reason string) string {
	switch reason {
	case "":
		return "unobserved"
	case focusHoldReason:
		return "focus"
	case idleBusyReason:
		return "load"
	case "debounce", reasonDockerUnavailable, reasonTimeoutBackoff:
		return reason
	case reasonYieldFit, ReasonFlightBusy, ReasonWorktreeRetained, ReasonWindowBoundary, ReasonContended, ReasonSignaled, ReasonDrainLost, ReasonWorktreeAddFailed, ReasonLaunchFailed, ReasonCleanupUnconfirmed, ReasonQuarantineBlocked:
		return reason
	}
	switch {
	case strings.HasPrefix(reason, "swap used "):
		return "swap_limit"
	case strings.HasPrefix(reason, "swap at or above limit:"), strings.HasPrefix(reason, "heavy device pressure:"), strings.HasPrefix(reason, "light device pressure:"), strings.HasPrefix(reason, "queue disk "):
		return "device_pressure"
	case strings.HasPrefix(reason, "now + effective limit "):
		return ReasonWindowBoundary
	case strings.HasPrefix(reason, "5-minute load per CPU "):
		return "load"
	default:
		return "other"
	}
}

func queueResourceOrigin(rec QueueRequestRecord) resourceadmission.Origin {
	o := ResourceOrigin(rec.Top, rec.Profile, "queue")
	if rec.CommonDir != "" {
		o.RepositoryID = localCloneID(rec.CommonDir)
	}
	return o
}
