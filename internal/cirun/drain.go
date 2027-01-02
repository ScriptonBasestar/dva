package cirun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
	"github.com/ScriptonBasestar/dva/internal/statedir"
)

// `dva ci queue drain` (dva TASK-639): one drain takes pending requests in
// queue order, gives each a fresh work tree under HostRoot()/drain, admits
// it with a queue-pool lease it holds itself and runs it through Run with
// HeldLease. The window decisions TASK-640 owns are the hooks in
// drain_hooks.go.

// Drain stop states («drain 한 번» 4–5). DrainReady is --dry-run only: at
// least one candidate would be tried.
const (
	DrainLoadHigh          = "load_high"
	DrainIdle              = "idle"
	DrainDeferred          = "deferred"
	DrainContended         = "contended"
	DrainAlreadyRunning    = "already_running"
	DrainSelfQuarantined   = "self_quarantined"
	DrainReady             = "ready"
	DrainQuarantineBlocked = "quarantine_blocked"
	DrainJoinCheckError    = "join_check_error"
	DrainWorktreeRetained  = "worktree_retained"
	DrainSignaled          = "signaled"
	DrainConfigError       = ReasonConfigError
	DrainStoreError        = ReasonStoreError
)

var drainExitCodes = map[string]int{
	DrainLoadHigh: 0, DrainIdle: 0, DrainDeferred: 0, DrainContended: 0,
	DrainAlreadyRunning: 0, DrainSelfQuarantined: 0, DrainReady: 0,
	DrainQuarantineBlocked: 3, DrainJoinCheckError: 3, DrainWorktreeRetained: 3,
	DrainSignaled: 4, DrainConfigError: 2, DrainStoreError: 5,
}

// DrainStateExit is the exit code of a stop state. A request's own result is
// never an exit code.
func DrainStateExit(state string) int {
	if code, ok := drainExitCodes[state]; ok {
		return code
	}
	return 1
}

// drainDisqualifyingEnv refuse a drain («drain 한 번» 1): the drain sets its
// own bounds, never reads a config outside its work tree, and never runs
// inside a supervisor, a resource-supervised run or a dva ci step. A dry run
// starts no requests and may inherit the supervisor setting.
var drainDisqualifyingEnv = []string{deadline.Env, deadline.BudgetEnv, config.EnvFileKey, "DVA_CI_SUPERVISOR", "DVA_RESOURCE_SUPERVISED", config.CIParentRunEnv}

// Test seams: the admission, the run and the flight record write.
var (
	drainAcquire     = resourceadmission.AcquireShare
	drainRun         = Run
	drainWriteFlight = writeFlight
)

// drainCleanupTimeout bounds the cleanup a drain does after its context ended.
const drainCleanupTimeout = 30 * time.Second

// DrainOptions is one `dva ci queue drain`.
type DrainOptions struct {
	worker  *workerImage
	observe bool
	// YieldAt stops new admissions at a cooperative boundary; running work keeps its own deadline.
	YieldAt time.Time
	// FitBeforeYield reserves admission, execution and grace before YieldAt.
	FitBeforeYield bool
	// PolicyPath is the resolved host policy path; PolicyError is why the CLI
	// could not resolve one.
	PolicyPath  string
	PolicyError error
	// SchedulePath is --schedule; empty means $DVA_CI_SCHEDULE.
	SchedulePath string
	DryRun       bool
	// Output receives the runs' step output and the drain's warnings, so the
	// stop document stays the only thing on standard output.
	Output io.Writer
}

// DrainCounts are the requests one drain handled.
type DrainCounts struct {
	Ran     int `json:"ran"`
	Joined  int `json:"joined"`
	Skipped int `json:"skipped"`
	Held    int `json:"held"`
}

// DrainCandidate is one pending request in a --dry-run document with the
// decision from the record's values: start, limit_unknown, exceeds_window,
// worktree_retained or the window's hold reason.
type DrainCandidate struct {
	Estimated      RequestEstimate `json:"estimated,omitzero"`
	EffectiveLimit string          `json:"effective_limit,omitempty"`
	RequestID      string          `json:"request_id"`
	Profile        string          `json:"profile"`
	Class          string          `json:"class,omitempty"`
	RequestedAt    time.Time       `json:"requested_at"`
	RetryQueuedAt  time.Time       `json:"retry_queued_at,omitzero"`
	RetryNotBefore time.Time       `json:"retry_not_before,omitzero"`
	Decision       string          `json:"decision"`
}

// ShortTurnDecision describes ordering before candidate admission, not execution.
type ShortTurnDecision struct {
	At       time.Time `json:"at"`
	Head     string    `json:"head_request_id"`
	Selected string    `json:"selected_request_id,omitempty"`
	Reason   string    `json:"reason"`
}

// DrainDocument is the drain's one stop document.
type DrainDocument struct {
	Pressure              *QueuePressure      `json:"queue_pressure,omitempty"`
	IdleSamples           int                 `json:"idle_samples,omitempty"`
	IdleObservation       string              `json:"idle_observation,omitempty"`
	IdleObservationDetail string              `json:"idle_observation_detail,omitempty"`
	IdleHeavyRequest      string              `json:"idle_heavy_request,omitempty"`
	IdleCandidate         string              `json:"idle_candidate,omitempty"`
	IdleCandidateResult   string              `json:"idle_candidate_result,omitempty"`
	IdleCandidateReason   string              `json:"idle_candidate_reason,omitempty"`
	ShortTurns            []ShortTurnDecision `json:"short_turns,omitempty"`
	WarningLightRequest   string              `json:"warning_light_request,omitempty"`
	SwapHeavyRequest      string              `json:"swap_heavy_request,omitempty"`
	State                 string              `json:"state"`
	StopReason            string              `json:"stop_reason,omitempty"`
	Detail                string              `json:"detail,omitempty"`
	DryRun                bool                `json:"dry_run,omitempty"`
	Processed             DrainCounts         `json:"processed"`
	HoldReasons           map[string]int      `json:"hold_reasons,omitempty"`
	Retained              []DrainRetained     `json:"retained,omitempty"`
	Candidates            []DrainCandidate    `json:"candidates,omitempty"`
	// The queue shares and the CPU count they come from (MON-007).
	QueueCoreShare  int `json:"queue_core_share"`
	QueuePointShare int `json:"queue_point_share"`
	CPUs            int `json:"cpus"`
	ExitCode        int `json:"exit_code"`
}

// drainPaths is where one drain keeps its state. State empty means the host
// CI state directory, which Run and the synchronous queue use.
type drainPaths struct {
	Drain  string
	Store  RequestStore
	Claims string
	State  string
}

func (p drainPaths) dirs() drainDirs {
	return drainDirs{Worktrees: filepath.Join(p.Drain, "worktrees"), Claims: p.Claims}
}

func hostDrainPaths() (drainPaths, error) {
	root, err := statedir.HostRoot()
	if err != nil {
		return drainPaths{}, fmt.Errorf("resolve host state directory: %w", err)
	}
	claims, err := resourceadmission.DefaultDirectory()
	if err != nil {
		return drainPaths{}, err
	}
	return drainPaths{Drain: filepath.Join(root, "drain"), Store: RequestStore{Dir: filepath.Join(root, "requests")}, Claims: claims}, nil
}

// DrainQueue runs one drain and returns its stop document. Every outcome,
// including a refusal before anything changed, is a document; its ExitCode
// is the command's exit code.
func DrainQueue(ctx context.Context, opts DrainOptions) DrainDocument {
	if !opts.DryRun {
		path, err := os.Executable()
		if err != nil {
			return DrainDocument{State: DrainConfigError, ExitCode: DrainStateExit(DrainConfigError), Detail: err.Error()}
		}
		opts.worker = watchWorker(path)
	}
	opts.observe = !opts.DryRun
	return runDrain(ctx, opts, hostDrainPaths)
}

type drainSetup struct {
	policy resourceadmission.Policy
	digest string
	sched  *Schedule
}

// readDrainSetup is «drain 한 번» 1 before anything is created, except the
// Git probe, which runDrain makes next so a signal that cuts it is told
// apart from a setup error.
func readDrainSetup(opts DrainOptions) (drainSetup, error) {
	var s drainSetup
	for _, name := range drainDisqualifyingEnv {
		if opts.DryRun && name == "DVA_CI_SUPERVISOR" {
			continue
		}
		if _, set := os.LookupEnv(name); set {
			return s, fmt.Errorf("%s is set; the drain sets its own bounds and reads its config only from its work trees", name)
		}
	}
	if opts.PolicyError != nil {
		return s, opts.PolicyError
	}
	var err error
	if s.policy, s.digest, err = resourceadmission.ReadPolicy(opts.PolicyPath); err != nil {
		return s, fmt.Errorf("read resource policy: %w", err)
	}
	schedulePath := opts.SchedulePath
	if schedulePath == "" {
		schedulePath = os.Getenv(ScheduleEnv)
	}
	if schedulePath == "" {
		return s, fmt.Errorf("no ci schedule: pass --schedule or set %s", ScheduleEnv)
	}
	if s.sched, err = ReadSchedule(schedulePath); err != nil {
		return s, err
	}
	s.sched.asyncDrain = true
	if s.policy.MaxHeavy < 1 {
		return s, fmt.Errorf("resource policy max_heavy %d is below 1; the drain needs a heavy slot", s.policy.MaxHeavy)
	}
	aging, err := time.ParseDuration(s.policy.AgingInterval)
	if err != nil {
		return s, fmt.Errorf("resource policy aging_interval: %w", err)
	}
	if err := s.sched.CheckPolicy(aging); err != nil {
		return s, err
	}
	return s, nil
}

// makeDrainDirs creates HostRoot()/drain and drain/worktrees with mode 0700
// and accepts them only as current-user-owned 0700 directories, not links.
func makeDrainDirs(p drainPaths) error {
	if err := requestStoreSupported(); err != nil {
		return err
	}
	for _, dir := range []string{p.Drain, p.dirs().Worktrees} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		if err := checkPrivateDir(info); err != nil {
			return fmt.Errorf("%s: %w", dir, err)
		}
	}
	return nil
}

func runDrain(ctx context.Context, opts DrainOptions, resolve func() (drainPaths, error)) DrainDocument {
	d := &drainer{opts: opts, excluded: map[string]bool{}, retainedAt: map[string]int{}}
	d.doc = DrainDocument{DryRun: opts.DryRun, QueueCoreShare: resourceadmission.QueueCoreShare(), CPUs: runtime.NumCPU()}
	setup, err := readDrainSetup(opts)
	if err != nil {
		return d.stop(DrainConfigError, err)
	}
	if err := checkCatFileNUL(ctx); err != nil {
		if ctx.Err() != nil {
			return d.stop(DrainSignaled, context.Cause(ctx))
		}
		return d.stop(DrainConfigError, err)
	}
	d.policy, d.digest, d.sched = setup.policy, setup.digest, setup.sched
	d.doc.QueuePointShare = resourceadmission.QueuePointShare(setup.policy)
	if d.paths, err = resolve(); err != nil {
		return d.stop(DrainConfigError, err)
	}
	d.dirs = d.paths.dirs()
	if err := makeDrainDirs(d.paths); err != nil {
		return d.stop(DrainConfigError, err)
	}
	lock, err := openOrCreatePrivate(filepath.Join(d.paths.Drain, "drain.lock"))
	if err != nil {
		return d.stop(DrainConfigError, fmt.Errorf("open drain lock: %w", err))
	}
	defer func() { _ = lock.Close() }()
	if err := tryLock(lock); err != nil {
		if lockContended(err) {
			return d.stop(DrainAlreadyRunning, errors.New("another drain holds drain.lock"))
		}
		return d.stop(DrainConfigError, fmt.Errorf("take drain lock: %w", err))
	}
	defer func() { _ = unlock(lock) }()
	if d.state, err = stateDirectory(d.paths.State); err != nil {
		return d.stop(DrainConfigError, err)
	}
	// --dry-run takes only the drain lock («drain 한 번» 1): it takes no
	// flight lock and reads no receipt, so the CI state directory is left as
	// it is.
	if !opts.DryRun {
		if err := os.MkdirAll(d.state, 0o700); err != nil {
			return d.stop(DrainConfigError, err)
		}
		if d.receipts, err = canonicalPath(d.state); err != nil {
			return d.stop(DrainConfigError, err)
		}
	}
	if opts.observe && !opts.DryRun {
		stop := d.startObserver(ctx)
		defer stop()
	}
	d.env = drainEnvNote()
	return d.run(ctx)
}

// drainer is one drain's state after the lock is held.
type drainer struct {
	observer              *drainObserver
	lightHold             string
	companionOf           string
	selectCtx             context.Context
	stageTree             string
	stageLease            *resourceadmission.Lease
	stageUntil            time.Time
	stageUncertain        bool
	side                  bool
	sideResult            candidateOutcome
	scanTail              map[string]bool
	resuming              bool
	scanOmitted           bool
	idleReady, activeIdle *idleProof
	warning               *warningWindow
	calm                  *calmWindow
	backfill              backfillTurn
	opts                  DrainOptions
	paths                 drainPaths
	dirs                  drainDirs
	policy                resourceadmission.Policy
	digest                string
	sched                 *Schedule
	state                 string // flight locks
	receipts              string // canonical receipt directory
	env                   map[string]string
	host                  HostSample
	filterSampleAt        time.Time
	focusHold             GateDecision
	doc                   DrainDocument
	// retained lists the paths left for the operator once each; retainedAt
	// indexes it by path.
	retained   []DrainRetained
	retainedAt map[string]int
	// A failed host probe applies to this drain only. Do not spend another
	// probe timeout per pending request when the daemon is down.
	dockerUnavailable bool
	// Unknown results and unavailable prerequisites wait for the next drain.
	excluded map[string]bool
}

func (d *drainer) retain(r DrainRetained) {
	if _, ok := d.retainedAt[r.Path]; ok {
		return
	}
	d.retainedAt[r.Path] = len(d.retained)
	d.retained = append(d.retained, r)
}

// retainedReason is the reason path was first retained with, or "".
func (d *drainer) retainedReason(path string) string {
	if i, ok := d.retainedAt[path]; ok {
		return d.retained[i].Reason
	}
	return ""
}

// stop ends the drain with state. A retained path turns a 0 stop into
// worktree_retained and keeps the state as stop_reason.
func (d *drainer) stop(state string, err error) DrainDocument {
	doc := d.doc
	doc.Retained = d.retained
	if len(d.retained) > 0 && DrainStateExit(state) == 0 && state != DrainAlreadyRunning {
		doc.StopReason, state = state, DrainWorktreeRetained
	}
	doc.State, doc.ExitCode = state, DrainStateExit(state)
	if err != nil {
		doc.Detail = err.Error()
	}
	return doc
}

func (d *drainer) warnf(format string, args ...any) {
	w := d.opts.Output
	if w == nil {
		w = os.Stderr
	}
	_, _ = fmt.Fprintf(w, "dva ci queue drain: "+format+"\n", args...)
}

// HostGate applies the light threshold before selection. A qualified idle
// candidate can proceed to its own fresh checks on CPU or swap holds.
func HostGate(s *Schedule, now time.Time, host HostSample) GateDecision {
	return s.Gate(now, false, 0, host)
}

// QueueHostGate lets the drain inspect ready short light requests when
// the common CPU threshold holds. A grant here never authorizes a candidate:
// the pinned profile, admission and the last host sample still decide.
func QueueHostGate(s *Schedule, now time.Time, host HostSample, records []QueueRequestRecord) GateDecision {
	gate := HostGate(s, now, host)
	if !s.asyncDrain || gate.preclaimHold != holdCPULoad {
		return gate
	}
	for _, rec := range records {
		if rec.State != RequestPending || queueDebounceUntil(rec).After(now) || rec.timeoutRetryAt(now).After(now) {
			continue
		}
		est := rec.EffectiveEstimate()
		limits, err := estimateLimits(est)
		if err != nil || !limits.shortLight {
			continue
		}
		if _, err := s.EffectiveLimit(limits); err != nil {
			continue
		}
		return s.gate(now, false, 0, host, true)
	}
	return gate
}

const reasonYieldFit = "yield_budget"

// pick preserves normal schedule decisions. Only the extra wait available
// until focus in an open window can be shortened by the reservation.
func (d *drainer) pick(now time.Time, heavy bool, limits ProfileLimits, host HostSample) (drainDecision, error) {
	pick, err := drainPick(d.sched, now, heavy, limits, host)
	if err != nil || !pick.Start || !d.opts.FitBeforeYield {
		return pick, err
	}
	latest := d.opts.YieldAt.Add(-pick.Remaining)
	if now.Add(max(limits.WaitTimeout, d.sched.MinWaitPeriod())).After(latest) {
		pick.Start, pick.Reason, pick.Detail = false, reasonYieldFit, "admission, execution and grace do not fit before yield_at"
	} else if latest.Before(pick.Deadline) {
		pick.Deadline, pick.Wait = latest, latest.Sub(now)
	}
	return pick, nil
}

func (d *drainer) runFits(remaining time.Duration) bool {
	return !d.opts.FitBeforeYield || !queueNow().Add(remaining).After(d.opts.YieldAt)
}

func (d *drainer) yieldDue() bool {
	return d.yieldReason() != nil
}

var errDrainYield = errors.New("yield_at reached; no further requests admitted")

// run is «drain 한 번» 3 and 4.
func (d *drainer) run(ctx context.Context) DrainDocument {
	apply := !d.opts.DryRun
	now := queueNow()
	lost, err := d.paths.Store.recoverLost(d.sched.MaxAttempts, now, apply)
	if err != nil {
		return d.stop(DrainStoreError, err)
	}
	items, err := d.dirs.planCleanup()
	if err != nil {
		return d.stop(DrainStoreError, fmt.Errorf("read drain work trees: %w", err))
	}
	var left []DrainRetained
	if apply {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainCleanupTimeout)
		left = d.dirs.applyCleanup(cctx, items)
		d.sweepCargoSlots()
		cancel()
	} else {
		left = d.dirs.plannedRetained(items)
	}
	for _, r := range left {
		d.retain(r)
	}
	if _, err := d.paths.Store.purgeFinished(d.sched.RetentionPeriod(), now, apply); err != nil {
		return d.stop(DrainStoreError, err)
	}
	if why := d.yieldReason(); why != nil {
		return d.stop(DrainDeferred, why)
	}
	if !apply {
		return d.dryRun(ctx, lost, now)
	}
	if err := d.paths.Store.recheckTargets(ctx); err != nil {
		return d.stop(DrainStoreError, err)
	}
	if err := d.readScan(); err != nil {
		return d.stop(DrainStoreError, err)
	}
	turnEnd := now.Add(drainTurnBudget)
	rechecked := false
	idleRefreshed := false
	for {
		records, err := d.paths.Store.drainSnapshot(queueNow())
		if err == nil && d.doc.Pressure == nil {
			d.doc.Pressure = ObserveQueuePressure(records, queueNow())
		}
		if err != nil {
			return d.stop(DrainStoreError, err)
		}
		if ctx.Err() != nil {
			return d.stop(DrainSignaled, context.Cause(ctx))
		}
		if why := d.yieldReason(); why != nil {
			return d.stop(DrainDeferred, why)
		}
		if !queueNow().Before(turnEnd) {
			// A settled last job is idle, not deferred. Inspect the live
			// snapshot without admitting another job or starting recovery.
			for i := range records {
				if records[i].State == RequestPending {
					return d.stop(DrainDeferred, errTurnEnd)
				}
			}
			if err := d.clearScan(); err != nil {
				return d.stop(DrainStoreError, err)
			}
			return d.stop(DrainIdle, nil)
		}
		d.setFilterHost(d.liveSample(ctx))
		sampledAt := queueNow()
		gate := QueueHostGate(d.sched, sampledAt, d.host, records)
		d.observeWindow(sampledAt, gate)
		if !gate.Start {
			d.observeLight("host_"+QueueReasonGroup(gate.Reason), "", "")
		}
		idleOnly := !gate.Start && (gate.preclaimHold == holdCPULoad || gate.preclaimHold == holdSwap) &&
			d.idleReady != nil && sampledAt.Before(d.idleReady.until) && gate.Mode == d.idleReady.mode
		if !gate.Start && !idleOnly {
			if heavy, observe := d.hostRecovery(sampledAt, d.host, records, gate.Mode); !rechecked && observe && queueNow().Before(turnEnd) {
				rechecked = true
				if d.recoverPressure(ctx, gate.Mode, records, heavy) {
					continue
				}
				if ctx.Err() != nil {
					return d.stop(DrainSignaled, context.Cause(ctx))
				}
				if why := d.yieldReason(); why != nil {
					return d.stop(DrainDeferred, why)
				}
			}
			return d.stop(DrainLoadHigh, errors.New(gate.Reason))
		}
		priorLoad := d.doc.HoldReasons["load"]
		priorHolds := d.doc.HoldReasons["swap_limit"] + d.doc.HoldReasons["device_pressure"]
		ran, waiting, restart := false, 0, false
		preserveScan := false
		pending := d.pendingTurn(ctx, records, now.Add(-d.sched.RetentionPeriod()), sampledAt, d.host)
		scanEnd := queueNow().Add(scanSlice)
		if turnEnd.Before(scanEnd) {
			scanEnd = turnEnd
		}
		for i, rec := range pending {
			if ctx.Err() != nil {
				return d.stop(DrainSignaled, context.Cause(ctx))
			}
			if d.excluded[rec.ID] {
				waiting++
				continue
			}
			if why := d.yieldReason(); why != nil {
				return d.stop(DrainDeferred, why)
			}
			if !queueNow().Before(scanEnd) {
				if i == 0 {
					return d.stop(DrainDeferred, errTurnEnd)
				}
				return d.pauseScan(pending[i:])
			}
			if queueDebounceUntil(rec).After(sampledAt) {
				out := d.hold(rec, "debounce", drainNote{preclaimHold: "debounce"})
				if out.kind == outcomeStop {
					return d.stop(out.state, out.err)
				}
				waiting++
				continue
			}
			eligible := d.idleReady != nil && idleEligible(rec, queueNow()) && queueNow().Before(d.idleReady.until)
			if idleOnly && !eligible {
				waiting++
				continue
			}
			if eligible {
				d.activeIdle, d.idleReady = d.idleReady, nil
				d.doc.IdleCandidate = rec.ID
				d.doc.IdleCandidateResult = "considering"
				d.doc.IdleCandidateReason = ""
			}
			out := d.candidate(ctx, rec)
			if out.kind != outcomeStop && d.sideResult.kind == outcomeStop {
				return d.stop(d.sideResult.state, d.sideResult.err)
			}
			if eligible && out.retryIdle && d.activeIdle != nil && queueNow().Before(d.activeIdle.until) {
				// A candidate-specific hold has not used the proof to run work.
				// The next candidate must still pass every fresh host recheck.
				d.idleReady = d.activeIdle
			}
			if eligible {
				switch out.kind {
				case outcomeHeld:
					d.doc.IdleCandidateResult = "held"
				case outcomeDone:
					d.doc.IdleCandidateResult = "finished_without_run"
				case outcomeRan:
					d.doc.IdleCandidateResult = "ran"
				case outcomeStop:
					d.doc.IdleCandidateResult = "stopped"
					d.doc.IdleCandidateReason = out.state
				}
			}
			var observationDeadline time.Time
			if d.activeIdle != nil {
				observationDeadline = d.activeIdle.observationDeadline
			}
			d.activeIdle = nil
			d.backfill.id = ""
			if eligible && !idleRefreshed && (out.refreshIdle || errors.Is(out.err, errIdleProofTTL)) && ctx.Err() == nil {
				// The candidate has released any worktree and lease. Allow one
				// bounded fresh observation, never a TTL extension.
				deadline, enough := idleRefreshDeadline(time.Now(), observationDeadline)
				if _, treeErr := os.Lstat(d.dirs.treePath(drainTreeHash(rec.CommonDir))); enough && errors.Is(treeErr, os.ErrNotExist) && queueNow().Before(turnEnd) {
					idleRefreshed = true
					refreshCtx, cancel := context.WithDeadline(ctx, deadline)
					ok := d.recoverPressure(refreshCtx, gate.Mode, pending, true)
					cancel()
					if ok {
						restart = true
						break
					}
				}
			}
			switch out.kind {
			case outcomeHeld:
				waiting++
			case outcomeStop:
				return d.stop(out.state, out.err)
			}
			if out.kind == outcomeRan {
				ran = true
				preserveScan = !d.scanTail[rec.ID]
				break
			}
		}
		if restart {
			continue
		}
		// Running an unrelated light job must not lose the saved tail.
		if ran && d.resuming && d.scanTail != nil && preserveScan {
			continue
		}
		// A real execution earns a fresh repository turn. A complete
		// sweep also returns to ordinary order, including on recovery.
		if err := d.clearScan(); err != nil {
			return d.stop(DrainStoreError, err)
		}
		if ran {
			continue
		}
		if waiting > 0 || d.scanOmitted {
			pressureHolds := d.doc.HoldReasons["swap_limit"] + d.doc.HoldReasons["device_pressure"]
			// HostGate admits light work between the two CPU limits. Only
			// observe heavy recovery after giving every ready light job a turn.
			mode := d.sched.ModeAt(sampledAt)
			recoverLoad := !rechecked && d.doc.HoldReasons["load"] > priorLoad && d.canRecheckLoad(sampledAt, d.host, pending)
			// A temporary pressure hold can clear in any heavy-enabled
			// window. Re-enter selection only after stable heavy samples.
			heavyWindow := mode == modeOpen || mode == modeLoad || d.sched.focusAdmission(mode)
			recoverDevice := heavyWindow && pressureHolds > priorHolds && d.host.pressureReason != nil && pressureSupported()
			if !rechecked && (recoverLoad || recoverDevice) && queueNow().Before(turnEnd) {
				rechecked = true
				if d.recoverPressure(ctx, mode, pending, true) {
					continue
				}
				if ctx.Err() != nil {
					return d.stop(DrainSignaled, context.Cause(ctx))
				}
				if why := d.yieldReason(); why != nil {
					return d.stop(DrainDeferred, why)
				}
			}
			return d.stop(DrainDeferred, nil)
		}
		return d.stop(DrainIdle, nil)
	}
}

// dryRun shows what a drain would decide from the records alone: nothing is
// written, no work tree is made and no lease or flight lock is taken.
func (d *drainer) dryRun(ctx context.Context, lost []QueueRequestRecord, started time.Time) DrainDocument {
	records, err := d.paths.Store.List(true)
	if err != nil {
		return d.stop(DrainStoreError, err)
	}
	recovered := map[string]QueueRequestRecord{}
	for _, r := range lost {
		recovered[r.ID] = r
	}
	now, host := queueNow(), sampleHost()
	ready := false
	for i, rec := range records {
		if r, ok := recovered[rec.ID]; ok {
			records[i] = r
		}
	}
	gate := QueueHostGate(d.sched, now, host, records)
	for _, rec := range d.pendingTurn(ctx, records, started.Add(-d.sched.RetentionPeriod()), now, host) {
		est := rec.EffectiveEstimate()
		c := DrainCandidate{Estimated: est, RequestID: rec.ID, Profile: rec.Profile, Class: est.Class, RequestedAt: rec.RequestedAt, RetryQueuedAt: rec.RetryQueuedAt}
		// The configured bound includes grace. It is not a runtime prediction.
		if limits, err := estimateLimits(est); err == nil {
			if bound, err := d.sched.EffectiveLimit(limits); err == nil {
				c.EffectiveLimit = bound.String()
			}
		}
		c.Decision = d.recordDecision(rec, est, now, host)
		if c.Decision == reasonTimeoutBackoff {
			c.RetryNotBefore = rec.timeoutRetryAt(now)
		}
		d.doc.Candidates = append(d.doc.Candidates, c)
		if c.Decision == "start" || c.Decision == "limit_unknown" || c.Decision == ReasonExceedsWindow {
			ready = true
		}
	}
	switch {
	case !gate.Start:
		return d.stop(DrainLoadHigh, errors.New(gate.Reason))
	case len(d.doc.Candidates) == 0:
		return d.stop(DrainIdle, nil)
	case ready:
		return d.stop(DrainReady, nil)
	default:
		return d.stop(DrainDeferred, nil)
	}
}

// recordDecision is the dry-run decision of one candidate. A tree the real
// drain would retain holds the request first («drain 한 번» 4.0).
func (d *drainer) recordDecision(rec QueueRequestRecord, est RequestEstimate, now time.Time, host HostSample) string {
	if _, ok := d.retainedAt[d.dirs.treePath(drainTreeHash(rec.CommonDir))]; ok {
		return ReasonWorktreeRetained
	}
	if queueDebounceUntil(rec).After(now) {
		return "debounce"
	}
	if rec.timeoutRetryAt(now).After(now) {
		return reasonTimeoutBackoff
	}
	limits, err := estimateLimits(est)
	if err != nil || (est.Class != "light" && est.Class != "heavy") || est.Timeout == "" || est.WaitTimeout == "" {
		return "limit_unknown"
	}
	heavy := est.Class == "heavy"
	if drainExceedsWindow(d.sched, now, heavy, limits) {
		return ReasonExceedsWindow
	}
	pick, err := d.pick(now, heavy, limits, host)
	switch {
	case err != nil:
		return "limit_unknown"
	case pick.Start:
		return "start"
	default:
		return pick.Reason
	}
}
