package cirun

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/federation"
)

// Only the invoking environment can opt in, never a checkout's env_file.
const FederationEnv = "DVA_CI_FEDERATION_FILE"

type federationRun struct {
	snapshot federatedInputs
	state    string
	client   *federation.Client
	key      string
	input    Attestation
}

func federationScope(c *federation.Client) (string, error) {
	fields := []string{c.Repository, c.Environment, c.Policy, c.Target, runtime.GOOS, runtime.GOARCH, config.StandardCIContractRevision}
	if c.IsStore() {
		// A build may stamp HEAD even with local edits. Bind the loaded executable.
		identity, err := reuseEngineHash()
		if err != nil {
			return "", err
		}
		fields = append(fields, "receipt-store-v1", identity)
	}
	b, _ := json.Marshal(fields)
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func sharedKey(k RequestKey, scope, inputs, profile string, o Options, prepare bool) (string, error) {
	// Strip only the machine-local path. Include content, permission bits, base,
	// env_file inputs, resolved steps, preparation and execution policy.
	if o.Scope == "" {
		o.Scope = "full"
	}
	k.CommonDir = scope
	k.direct = ""
	digest, err := k.Digest()
	if err != nil {
		return "", err
	}
	b, err := json.Marshal([]any{"dva.verification.v1", digest, inputs, profile, o.Contract, o.Entrypoint, o.Scope, prepare, environmentValue(o.Env, "DVA_CI_TARGET")})
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func prepareFederation(ctx context.Context, o Options, source *KeySource, rec *QueueRequestRecord, files []EnvFileState) (*federationRun, error) {
	path := os.Getenv(FederationEnv)
	store := UseReceiptStore(o)
	if store {
		path = sharingPath()
	}
	if rec != nil && rec.FederationScope == "" {
		return nil, nil
	}
	if path == "" && rec == nil {
		return nil, nil
	}
	if o.Fresh || len(o.Profile.ExternalGitInputs) > 0 || o.Scope == "partial" {
		return nil, errors.New("federation requires a complete, non-fresh profile without external Git inputs")
	}
	load := federation.Load
	if store {
		load = federation.LoadStore
	}
	c, err := load(path, o.Root)
	if err != nil {
		return nil, err
	}
	scope, err := federationScope(c)
	if err != nil {
		return nil, err
	}
	a, err := fingerprint(ctx, o.Root)
	if err != nil {
		return nil, err
	}
	if !a.Available || a.Before == "" || a.Commit == "" || a.Dirty == nil || *a.Dirty {
		return nil, errors.New("federation requires a clean, measurable Git checkout")
	}
	var k RequestKey
	if rec != nil {
		if rec.FederationScope != scope || rec.Head != a.Commit {
			return nil, errors.New("federation policy or candidate changed since queue submission")
		}
		k, err = drainRekey(*rec, files)(a)
	} else {
		k, err = requestKey(ctx, o.Root, o, *source, a)

	}
	if err != nil {
		return nil, err
	}
	snapshot, err := pinFederatedInputs(ctx, o, source, rec, &k)
	if err != nil {
		return nil, err
	}
	pd, err := resolvedProfileDigest(o)
	if err != nil {
		return nil, err
	}
	key, err := sharedKey(k, scope, a.Before, pd, o, rec != nil && o.Profile.QueuePrepare != nil)
	if err != nil {
		return nil, err
	}
	return &federationRun{snapshot: snapshot, state: o.StateDir, client: c, key: key, input: a}, nil
}

// Publish only the verdict and step observations. Logs, local paths, environment,
// process details and failure text never leave the executor.
type sharedEvidence struct {
	Run               string
	Started, Finished time.Time
	Steps             []sharedStep
}
type sharedStep struct {
	Name, Status       string
	LaunchFailed       bool
	UnverifiedExitCode int
}

func evidenceFor(r Report, a Attestation) (string, []byte, error) {
	if !a.Available || a.Commit == "" || a.Before == "" || !r.Attestation.Available || r.CleanupUncertain || r.Attestation.Commit != a.Commit || r.Attestation.Before != a.Before || r.Attestation.After != a.Before || r.Attestation.Dirty == nil || *r.Attestation.Dirty {
		return "", nil, errors.New("cannot publish uncertain or changed verification inputs")
	}
	outcome := "pass"
	failed, _ := failedVerdict(r.Steps)
	hasSuccess := false
	for _, step := range r.Steps {
		switch step.Status {
		case "succeeded":
			hasSuccess = true
		case "skipped":
		default:
			if r.Status == "succeeded" {
				return "", nil, errors.New("inconsistent shared step status")
			}
		}
	}
	switch {
	case r.Status == "failed" && failed:
		outcome = "fail"
	case r.Status == "succeeded" && !failed && hasSuccess && (r.Contract == "" || (r.Scope == "full" && r.Satisfied != nil && *r.Satisfied)):
	default:
		return "", nil, errors.New("no conclusive federation verdict")
	}
	e := sharedEvidence{Run: r.ID, Started: r.StartedAt, Finished: r.FinishedAt}
	for _, s := range r.Steps {
		e.Steps = append(e.Steps, sharedStep{s.Name, s.Status, s.LaunchFailed, s.UnverifiedExitCode})
	}
	b, err := json.Marshal(e)
	return outcome, b, err
}

func (f *federationRun) receive(ctx context.Context, o Options, l *federation.Lease) (Report, error) {
	var e sharedEvidence
	if err := json.Unmarshal(l.Payload, &e); err != nil {
		return Report{}, err
	}
	if !safeID(e.Run) || e.Started.IsZero() || e.Finished.Before(e.Started) || len(e.Steps) == 0 {
		return Report{}, errors.New("invalid shared verification evidence")
	}
	a, err := fingerprint(ctx, o.Root)
	if err != nil {
		return Report{}, err
	}
	if a.Commit != f.input.Commit || a.Before != f.input.Before || a.Dirty == nil || *a.Dirty {
		return Report{}, errors.New("checkout changed while joining verification")
	}
	if err = f.snapshot.check(); err != nil {
		return Report{}, err
	}
	a.After = a.Before
	r := Report{Root: o.Root, Profile: o.ProfileName, Subproject: o.Subproject, Request: o.Request, Attestation: a, Status: "succeeded", StartedAt: e.Started, FinishedAt: e.Finished, Duration: e.Finished.Sub(e.Started), SharedRun: e.Run}
	for _, s := range e.Steps {
		r.Steps = append(r.Steps, StepReport{Name: s.Name, Status: s.Status, LaunchFailed: s.LaunchFailed, UnverifiedExitCode: s.UnverifiedExitCode})
	}
	if l.State == "fail" {
		r.Status = "failed"
		r.Error = "shared verification failed"
	}
	applyCIContractEvidence(&r, o)
	completeCIContractEvidence(&r)
	outcome, _, err := evidenceFor(r, a)
	if err != nil || outcome != l.State {
		return Report{}, errors.New("shared evidence contradicts signed verdict")
	}
	r.ID, err = runID()
	if err != nil {
		return Report{}, err
	}
	state, err := stateDirectory(o.StateDir)
	if err != nil {
		return Report{}, err
	}
	if err = os.MkdirAll(state, 0700); err != nil {
		return Report{}, err
	}
	if err = writeReport(state, r); err != nil {
		return Report{}, err
	}
	if r.Status == "failed" {
		return r, errors.New(r.Error)
	}
	return r, nil
}

var errRemoteBusy = errors.New("shared verification in progress")

func (f *federationRun) run(ctx context.Context, o Options, local func() (Report, error)) (Report, error) {
	if f == nil {
		return local()
	}
	if err := f.snapshot.check(); err != nil {
		return Report{}, err
	}
	if f.client.IsStore() {
		return f.runStore(ctx, o, local)
	}
	l, err := f.client.Claim(ctx, f.key)
	if err != nil {
		return Report{}, err
	}
	if l.Owner && l.State == "running" {
		stop := l.KeepAlive(ctx)
		r, runErr := local()
		heartbeatErr := stop()
		outcome, payload, proofErr := evidenceFor(r, f.input)
		proofErr = errors.Join(proofErr, f.snapshot.check())
		if proofErr != nil {
			if !r.CleanupUncertain && !stepStarted(r) {
				cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				defer cancel()
				if releaseErr := l.ReleaseUnstarted(cleanup); releaseErr == nil {
					return r, errors.Join(runErr, proofErr)
				} else {
					proofErr = errors.Join(proofErr, releaseErr)
				}
			}
			return r, errors.Join(errPublication, runErr, heartbeatErr, proofErr)
		}
		if err = f.publish(ctx, l, outcome, payload); err != nil {
			return r, errors.Join(errPublication, runErr, heartbeatErr, err)
		}
		return r, runErr
	}
	for l.State == "pending" || l.State == "running" || l.State == "reconciling" {
		if o.Request != nil {
			return Report{}, errRemoteBusy
		}
		select {
		case <-ctx.Done():
			return Report{}, ctx.Err()
		case <-time.After(2 * time.Second):
		}
		l, err = f.observe(ctx)
		if err != nil {
			return Report{}, err
		}
	}
	return f.receive(ctx, o, l)
}

func (d *drainer) observeFederation(ctx context.Context, h string, rec QueueRequestRecord, dc *drainConfig, note drainNote) (candidateOutcome, bool) {
	f, err := prepareFederation(ctx, dc.opts, nil, &rec, dc.envFiles)
	if err == nil && f == nil {
		return candidateOutcome{}, false
	}
	if err == nil {
		var l *federation.Lease
		if f.client.IsStore() && (rec.Executor != "" || rec.ExpectedKey != "" || rec.ExpectedGeneration != 0) {
			return d.skipTree(ctx, h, rec, ReasonInvalidRequest, note, errors.New("receipt storage cannot dispatch workers")), true
		}
		if rec.ExpectedKey != "" && rec.ExpectedKey != f.key {
			d.removeTree(ctx, h)
			return stopWith(DrainJoinCheckError, errors.New("worker checkout does not match requested verification")), true
		}
		opts := dc.opts
		opts.StateDir = d.receipts
		opts.Request = &RequestObservation{ID: rec.ID, Root: rec.Root, Head: rec.Head, Base: rec.Base, Attempt: rec.Attempts + 1}
		l, err = f.lookup(ctx, opts)
		if err == nil {
			if rec.ExpectedGeneration > 0 && rec.ExpectedGeneration != l.Generation {
				return d.skipTree(ctx, h, rec, ReasonInvalidRequest, note, errors.New("remote verification generation retired")), true
			}
			switch l.State {
			case "pending":
				if rec.Executor != "" {
					err = f.client.Enqueue(ctx, f.key, l.Generation, federation.Job{Head: rec.Head, Base: rec.Base, Profile: rec.Profile, Subproject: rec.Subproject, Executor: rec.Executor})
					if err != nil {
						break
					}
					d.removeTree(ctx, h)
					note.Detail = "federation: waiting for " + rec.Executor
					return d.hold(rec, ReasonFlightBusy, note), true
				}
				dc.shared = f
				return candidateOutcome{}, false
			case "running", "reconciling":
				d.removeTree(ctx, h)
				note.Detail = "federation: " + l.State
				return d.hold(rec, ReasonFlightBusy, note), true
			case "pass", "fail":
				var r Report
				r, err = f.receive(ctx, opts, l)
				if r.ID != "" {
					d.removeTree(ctx, h)
					d.doc.Processed.Joined++
					return d.finish(rec, drainResult{State: resultState(r.Status), Reason: "federation_joined", Counted: true, Receipt: filepath.Join(d.receipts, r.ID+".json"), Note: note}, outcomeDone), true
				}
			}
		}
	}
	d.removeTree(ctx, h)
	return stopWith(DrainJoinCheckError, fmt.Errorf("federation lookup for %s: %w", rec.ID, err)), true
}

func queueFederationScope(path, root string) (string, error) {
	c, err := federation.Load(path, root)
	if err != nil {
		return "", err
	}
	return federationScope(c)
}

// RunFederated joins before taking any local execution resources. CI runners
// call the same entrypoint as interactive shells.
func RunFederated(ctx context.Context, o Options, source KeySource, q *QueueRequest) (Report, error) {
	ext, err := deadline.Start(time.Now())
	if err != nil {
		return Report{}, err
	}
	ctx, stop := ext.Bound(ctx)
	defer stop()
	f, err := prepareFederation(ctx, o, &source, nil, nil)
	if err != nil {
		return Report{}, err
	}
	if f == nil {
		return Report{}, errors.New("missing verification policy")
	}
	budget, err := time.ParseDuration(o.Profile.Timeout)
	if err != nil || budget <= 0 {
		return Report{}, errors.New("federation requires a bounded profile timeout")
	}
	if q != nil {
		budget += q.Wait
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	// Local queue gates run before claim, so a wait timeout never strands an
	// execution that could not start. Observe a terminal result without admission.
	{
		l, err := f.lookup(ctx, o)
		if err != nil {
			return Report{}, err
		}
		if l.State == "pass" || l.State == "fail" {
			return f.receive(ctx, o, l)
		}
		o.shared = f
		if q != nil {
			return RunQueued(ctx, o, *q)
		}
		if ManagedDirect(o) {
			return RunDirect(ctx, o, source)
		}
	}
	return f.run(ctx, o, func() (Report, error) { return Run(ctx, o) })
}
