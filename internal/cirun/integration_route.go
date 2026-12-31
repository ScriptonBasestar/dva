package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// IntegrationRoute selects an execution venue for one immutable comparison.
// Remote capacity is an observation by the caller, never a reservation.
type IntegrationRoute struct {
	Dir, Head, Base, RequestID                string
	PolicyPath, SchedulePath                  string
	RemoteRunning, RemotePending, RemoteLimit int
}

type RouteDecision struct {
	Schema    string `json:"schema"`
	Head      string `json:"head"`
	Base      string `json:"base"`
	Decision  string `json:"decision"`
	RequestID string `json:"request_id"`
	Reason    string `json:"reason"`
}

func (d RouteDecision) with(decision, reason string) RouteDecision {
	d.Decision, d.Reason = decision, reason
	return d
}

func (r IntegrationRoute) fallback(d RouteDecision, reason string) RouteDecision {
	if r.RemoteRunning < r.RemoteLimit && r.RemotePending < r.RemoteLimit-r.RemoteRunning {
		return d.with("remote", reason)
	}
	return d.with("wait", reason)
}

// RouteIntegration observes the current queue before taking a host sample.
// Recheck the entire queue under the writer lock before committing a new
// request or returning a remote choice. Repeated polls do not append joins.
func (s RequestStore) RouteIntegration(ctx context.Context, r IntegrationRoute) (RouteDecision, error) {
	d := RouteDecision{Schema: "dva-ci-route/1", Head: r.Head, Base: r.Base}
	if r.RemoteRunning < 0 || r.RemotePending < 0 || r.RemoteLimit < 0 || r.RemoteLimit == 0 && (r.RemoteRunning != 0 || r.RemotePending != 0) {
		return d, errors.New("invalid remote capacity")
	}
	if r.RequestID != "" && !ValidRequestID(r.RequestID) {
		return d, errors.New("invalid request ID")
	}
	if r.Head == "" || r.Base == "" || r.Head == r.Base {
		return d, errors.New("route requires distinct full head and base commits")
	}
	in := IntakeRequest{Dir: r.Dir, Head: r.Head, Base: r.Base, CheckDirty: true, Profile: "integrate", IntakePath: IntakePathExplicitHead, QueueIntent: QueueIntent{QueuePurpose: "required"}}
	rec, refusal, err := prepareQueueRequest(ctx, in, nil)
	if err != nil {
		return d, err
	}
	if refusal != nil {
		return d, fmt.Errorf("prepare integrate request: %s: %s", refusal.Reason, refusal.Detail)
	}
	if rec.Head != r.Head || rec.Base != r.Base || rec.RelPath != "." || rec.Executor != "" || rec.FederationScope != "" || rec.QueuePolicy != "all" || rec.QueuePurpose != "required" {
		return d, errors.New("route requires a local root integrate profile with pinned required requests")
	}
	if _, err := requestGitOutput(ctx, rec.Top, "merge-base", "--is-ancestor", rec.Base, rec.Head); err != nil {
		return d, errors.New("base must be an ancestor of head")
	}
	dc, _, skip := resolveDrainConfig(ctx, rec, rec.Top, nil)
	if skip != nil {
		return d, skip
	}
	if dc.opts.Contract != config.StandardCIContract || dc.opts.Profile.QueueRequiredPolicy != "all" {
		return d, errors.New("route requires ci.contract standard and integrate queue_required_policy all")
	}
	a, err := fingerprint(ctx, rec.Top)
	if err != nil {
		return d, err
	}
	if !a.Available || a.Commit != rec.Head || a.Dirty == nil || *a.Dirty {
		return d, errors.New("route requires a clean worktree at head")
	}
	if r.RequestID != "" {
		d.RequestID = r.RequestID
	}
	if existing, err := s.routeLookup(d, rec, dc.opts, a); err != nil || existing.Decision != "" {
		return existing, err
	}
	if r.RequestID != "" {
		return d.with("failed", "request_unavailable"), nil
	}
	reason := r.localHold(ctx, rec.Estimate)
	source := queueSubmission(ctx, rec)
	source.IntakePath, source.PurposeSource = IntakePathExplicitHead, "explicit"
	if err := source.checkPurposeReference(os.Getenv("DVA_CI_PURPOSE_REF")); err != nil {
		return d, err
	}
	decision, err := s.routeSubmit(ctx, r, d, rec, dc.opts, a, source, reason)
	if err == nil && decision.Reason == "recorded" {
		if err := s.notifyScheduler(); err != nil {
			return decision.with("local", "recorded_wake_failed"), nil
		}
	}
	return decision, err
}

func (s RequestStore) routeLookup(d RouteDecision, rec QueueRequestRecord, opts Options, a Attestation) (RouteDecision, error) {
	lock, err := s.lock(false)
	if err != nil || lock == nil {
		return d, err
	}
	defer releaseStoreLock(lock)
	rows, err := s.readAll()
	if err != nil {
		return d, err
	}
	for _, prior := range slices.Backward(rows) {
		if prior.Key == rec.Key {
			if d.RequestID != "" && d.RequestID != prior.ID {
				return d.with("failed", "request_mismatch"), nil
			}
			return s.routeExisting(d, rec, prior, opts, a)
		}
	}
	return d, nil
}

func (s RequestStore) routeSubmit(ctx context.Context, r IntegrationRoute, d RouteDecision, rec QueueRequestRecord, opts Options, a Attestation, source QueueSubmission, hold string) (RouteDecision, error) {
	lock, err := s.lock(true)
	if err != nil {
		return d, err
	}
	defer releaseStoreLock(lock)
	rows, err := s.readAll()
	if err != nil {
		return d, err
	}
	if err := ctx.Err(); err != nil {
		return d, err
	}
	for _, prior := range slices.Backward(rows) {
		if prior.Key == rec.Key {
			return s.routeExisting(d, rec, prior, opts, a)
		}
		// A queued job has no lease yet. Account for it before admitting a
		// second contender. The drain still enforces actual capacity at launch.
		if prior.Live() && prior.Executor == "" && prior.FederationScope == "" && (prior.State == RequestPending || prior.CommonDir == rec.CommonDir) {
			hold = "local_queue_busy"
		}
	}
	if hold != "" {
		return r.fallback(d, hold), nil
	}
	submitted, err := s.submitLocked(rows, rec, false, source, nil, func(string) error { return nil })
	if err != nil {
		return d, err
	}
	if submitted.Outcome != submitRecorded {
		return d, errors.New("integrate request was not recorded")
	}
	d.RequestID = submitted.Record.ID
	return d.with("local", "recorded"), nil
}

func (s RequestStore) routeExisting(d RouteDecision, rec, previous QueueRequestRecord, opts Options, a Attestation) (RouteDecision, error) {
	d.RequestID = previous.ID
	var binding string
	if _, err := s.readRecordBound(previous.ID, &binding); err != nil {
		return d, err
	}
	if previous.Key != rec.Key || previous.UID != os.Getuid() || previous.RequestedAt.IsZero() || previous.CommonDir != rec.CommonDir || previous.Head != rec.Head || previous.Base != rec.Base ||
		previous.Profile != rec.Profile || previous.RelPath != rec.RelPath || previous.ConfigPath != rec.ConfigPath || previous.KeyConfigPath != rec.KeyConfigPath ||
		previous.QueuePurpose != "required" || previous.QueuePolicy != "all" || previous.Fresh != rec.Fresh || previous.StagedInput ||
		previous.QueueSeries != "" || previous.Executor != "" || previous.FederationScope != "" || previous.Subproject != "" || previous.InterruptBy != "" ||
		!equalEnvStates(previous.EnvFiles, rec.EnvFiles) {
		return d.with("failed", "request_mismatch"), nil
	}
	if previous.Live() {
		return d.with("local", "in_progress"), nil
	}
	if previous.State != RequestPass {
		return d.with("failed", "terminal_failure"), nil
	}
	if !eligibleResult(previous) {
		return d.with("failed", "invalid_receipt"), nil
	}
	report, err := readResultReceipt(filepath.Join(filepath.Dir(s.Dir), "ci"), previous.Receipt)
	if err != nil || !matchesResult(previous, report) || !routePass(previous, report, opts, a) {
		return d.with("failed", "invalid_receipt"), nil
	}
	return d.with("reuse", "verified_pass"), nil
}

func routePass(rec QueueRequestRecord, report Report, opts Options, a Attestation) bool {
	p := report.Provenance
	if report.Error != "" || p == nil || p.Version != 1 || p.Trigger != "queue_drain" || p.ConfigPath != opts.ConfigPath || report.Fresh != rec.Fresh {
		return false
	}
	engine, err := reuseEngineHash()
	if err != nil || engine == "" || engine != p.EngineSHA256 {
		return false
	}
	digest, err := resolvedProfileDigest(opts)
	if err != nil || digest != p.ProfileSHA256 {
		return false
	}
	opts.Request = report.Request
	standard := standardEvidence(rec, report)
	if standard == nil || !standard.Satisfied || standard.ContractRevision != config.StandardCIContractRevision || !coveredStepsPassed(executionProfile(opts).Steps, report) {
		return false
	}
	measured := report.Attestation
	return measured.Available && measured.Commit == rec.Head && measured.Dirty != nil && !*measured.Dirty &&
		measured.Before != "" && measured.Before == measured.After && measured.Before == a.Before
}

func (r IntegrationRoute) localHold(ctx context.Context, est RequestEstimate) string {
	path := r.PolicyPath
	if path == "" {
		var set bool
		path, set = os.LookupEnv("DVA_RESOURCE_POLICY")
		if !set {
			home, err := os.UserHomeDir()
			if err != nil {
				return "local_policy_unavailable"
			}
			path = filepath.Join(home, ".config", "dva", "resource-policy.json")
		}
	}
	schedule := r.SchedulePath
	if schedule == "" {
		schedule = os.Getenv(ScheduleEnv)
	}
	if !filepath.IsAbs(path) || !filepath.IsAbs(schedule) {
		return "local_policy_unavailable"
	}
	setup, err := readDrainSetup(DrainOptions{PolicyPath: path, SchedulePath: schedule, DryRun: true})
	if err != nil {
		return "local_policy_unavailable"
	}
	limits, err := estimateLimits(est)
	if err != nil {
		return "local_policy_unavailable"
	}
	pick, err := drainPick(setup.sched, time.Now(), est.Class == "heavy", limits, SampleHost())
	if err != nil || !pick.Start {
		return "local_window_held"
	}
	dir, err := resourceadmission.DefaultDirectory()
	if err != nil {
		return "local_capacity_unavailable"
	}
	claims, err := resourceadmission.StatusForPolicy(ctx, dir, setup.policy, setup.digest)
	if err != nil {
		return "local_capacity_unavailable"
	}
	if !routeFits(est, setup.policy, claims) {
		return "local_capacity_held"
	}
	return ""
}

func routeFits(est RequestEstimate, p resourceadmission.Policy, claims []resourceadmission.StatusEntry) bool {
	cores := resourceadmission.QueueCores(est.Class, est.Cores)
	if resourceadmission.CheckQueueShare(p, est.Class, cores) != nil {
		return false
	}
	running, heavy, used, points := 0, 0, 0, 0
	for _, claim := range claims {
		weight := p.Weights[claim.Class]
		if claim.Liveness != "held" || claim.State != "running" || weight < 1 {
			return false
		}
		running++
		used += weight
		if claim.Class == "heavy" {
			heavy++
		}
		if claim.Pool == resourceadmission.QueuePool {
			if claim.Cores < 1 {
				return false
			}
			points += weight
			cores += claim.Cores
		}
	}
	weight := p.Weights[est.Class]
	return running < p.MaxRunning && (est.Class != "heavy" || heavy < p.MaxHeavy) && used+weight <= p.Capacity &&
		points+weight <= resourceadmission.QueuePointShare(p) && cores <= resourceadmission.QueueCoreShare()
}
