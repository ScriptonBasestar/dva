package cirun

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

func outputOrDiscard(w io.Writer) io.Writer {
	if w == nil {
		return io.Discard
	}
	return w
}
func warn(ctx context.Context, w io.Writer, d time.Duration, id string) {
	select {
	case <-time.After(d):
		_, _ = fmt.Fprintf(w, "dva ci %s still running after %s\n", id, d)
	case <-ctx.Done():
	}
}

type lockedWriter struct {
	mu  sync.Mutex
	w   io.Writer
	err error
}

type progressIntervalKey struct{}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.w.Write(p)
	w.err = errors.Join(w.err, err)
	return n, err
}

func execute(ctx context.Context, root string, p config.CIProfile, inherited []string, out io.Writer, checkpoint func([]StepReport) error, snapshots ...func([]StepReport) error) ([]StepReport, error) {
	n := len(p.Steps)
	reports := make([]StepReport, n)
	byName := map[string]int{}
	for i, s := range p.Steps {
		if s.Name == "" || (s.Run == "" && s.OCI == nil) {
			return reports, errors.New("ci steps require name and run")
		}
		if _, ok := byName[s.Name]; ok {
			return reports, fmt.Errorf("duplicate ci step %q", s.Name)
		}
		byName[s.Name] = i
		reports[i] = StepReport{Name: s.Name, Status: "pending"}
	}
	deps := make([][]int, n)
	for i, s := range p.Steps {
		for _, name := range s.DependsOn {
			j, ok := byName[name]
			if !ok {
				return reports, fmt.Errorf("step %q depends on unknown step %q", s.Name, name)
			}
			deps[i] = append(deps[i], j)
		}
	}
	max := p.MaxParallel
	if max < 1 {
		max = 1
	}
	if max > n {
		max = n
	}
	workers, source := stepWorkerBudget(p, inherited)
	if scope, ok := ctx.Value(compositionRuntimeKey{}).(compositionRuntime); ok && scope.workers != nil {
		workers, source = scope.workers.jobs, scope.workers.source
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		i   int
		r   StepReport
		err error
	}
	done := make(chan result, n)
	interval := 30 * time.Second
	if v, ok := ctx.Value(progressIntervalKey{}).(time.Duration); ok && v > 0 {
		interval = v
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	started := time.Now()
	running := 0
	complete := 0
	failed := false
	fatal := false
	var stepErr error
	onlyExecutionExpiry := true
	dependencyState := func(i int) (ready, blocked bool) {
		ready = true
		for _, dependency := range deps[i] {
			switch reports[dependency].Status {
			case "succeeded":
				continue
			case "failed", "timed_out", "canceled", "skipped":
				return false, true
			default:
				ready = false
			}
		}
		return ready, false
	}
	markSkipped := func(i int) error {
		reports[i].Status = "skipped"
		reports[i].SkipReason = "dependency"
		complete++
		if err := checkpoint(reports); err != nil {
			return fmt.Errorf("checkpoint skipped step %q: %w", p.Steps[i].Name, err)
		}
		return nil
	}
	resume, _ := ctx.Value(retryStepsKey{}).(retryPlan)
	start := func(i int) error {
		inputs := resume.inputs(ctx, root, p.Steps[i], inherited, workers)
		if proof, ok := resume.hits[p.Steps[i].Name]; ok && inputs != "" && inputs == proof.Key {
			now := time.Now()
			reports[i] = StepReport{Name: p.Steps[i].Name, Status: "succeeded", StartedAt: now, FinishedAt: now, Reuse: &proof}
			complete++
			_, _ = fmt.Fprintf(out, "ci step %s resumed from request attempt %s\n", p.Steps[i].Name, proof.OriginalRunID)
			return checkpoint(reports)
		}
		stepEnv, stepWorkers, stepSource := inherited, workers, source
		if bridge, ok := ctx.Value(hostSlotBridgeKey{}).(*hostSlotBridge); ok && p.Steps[i].HostSlot {
			stepEnv = setCIEnvironment(stepEnv, "DVA_RESOURCE_SUPERVISED", "1")
			if limit := bridge.policy.WorkerLimits["heavy"]; limit > 0 {
				stepWorkers = min(stepWorkers, limit)
				stepSource = "admission"
				stepEnv = setCIEnvironment(stepEnv, "DVA_RESOURCE_WORKER_LIMIT", strconv.Itoa(limit))
			}
		}
		reports[i].Status = "running"
		reports[i].StartedAt = time.Now()
		if p.Steps[i].OCI == nil {
			_, _, reports[i].WorkerBudget = nativeBudget(p.Steps[i], stepEnv, stepWorkers, stepSource)
		}
		if err := checkpoint(reports); err != nil {
			reports[i].Status = "pending"
			reports[i].StartedAt = time.Time{}
			reports[i].WorkerBudget = nil
			return fmt.Errorf("checkpoint started step %q: %w", p.Steps[i].Name, err)
		}
		running++
		_, _ = fmt.Fprintf(out, "ci dispatch step=%s completed=%d/%d\n", p.Steps[i].Name, complete, n)
		startedAt := reports[i].StartedAt
		go func() {
			r, e := runConditionedStep(ctx, root, p.Steps[i], stepEnv, stepWorkers, stepSource, out, startedAt)
			if e == nil && inputs != "" && inputs == resume.inputs(ctx, root, p.Steps[i], stepEnv, stepWorkers) {
				r.RetryInputs = inputs
			}
			done <- result{i, r, e}
		}()
		return nil
	}
	turn, _ := ctx.Value(stageKey{}).(stageTurn)
	if turn != nil {
		ctx = context.WithValue(ctx, stageKey{}, stageTurn(nil))
	}
	for complete < n {
		if turn != nil && !failed && !fatal && running == 0 && complete > 0 && ctx.Err() == nil {
			if err := turn(ctx); err != nil {
				stepErr = errors.Join(stepErr, err)
				onlyExecutionExpiry = false
				fatal = true
				cancel()
			}
		}
		if ctx.Err() != nil {
			fatal = true
		}
		// A failed prerequisite is terminal for every descendant, but it must not
		// stop independent work when fail_fast is explicitly disabled. Repeating
		// the scan propagates skipped state even when a descendant appears first in
		// declaration order.
		for !fatal {
			changed := false
			for i := range p.Steps {
				if reports[i].Status != "pending" {
					continue
				}
				_, blocked := dependencyState(i)
				if !blocked {
					continue
				}
				if err := markSkipped(i); err != nil {
					stepErr = errors.Join(stepErr, err)
					onlyExecutionExpiry = false
					fatal = true
					cancel()
					break
				}
				changed = true
			}
			if !changed {
				break
			}
		}
		for !fatal && running < max {
			next := -1
			for i := range p.Steps {
				ready, blocked := dependencyState(i)
				if reports[i].Status == "pending" && ready && !blocked {
					next = i
					break
				}
			}
			if next < 0 {
				break
			}
			if err := start(next); err != nil {
				stepErr = errors.Join(stepErr, err)
				onlyExecutionExpiry = false
				fatal = true
				cancel()
				break
			}
		}
		if running == 0 {
			if !fatal && complete < n {
				return reports, errors.New("ci step dependency cycle")
			}
			for i := range reports {
				if reports[i].Status == "pending" {
					reports[i].Status = "skipped"
					complete++
				}
			}
			break
		}
		var r result
		select {
		case r = <-done:
		case <-ticker.C:
			for _, snapshot := range snapshots {
				if err := snapshot(reports); err != nil {
					_, _ = fmt.Fprintf(out, "ci native snapshot warning: %v\n", err)
				}
			}
			var active []string
			for _, report := range reports {
				if report.Status == "running" {
					active = append(active, report.Name)
				}
			}
			_, _ = fmt.Fprintf(out, "ci progress completed=%d/%d running=%d pending=%d elapsed=%s active=%s\n", complete, n, running, n-complete-running, time.Since(started).Round(time.Second), strings.Join(active, ","))
			continue
		}
		running--
		complete++
		reports[r.i] = r.r
		if r.r.UnverifiedExitCode != 0 {
			_, _ = fmt.Fprintf(out, "ci step %s verification=unverified exit_code=%d\n", r.r.Name, r.r.UnverifiedExitCode)
		}
		_, _ = fmt.Fprintf(out, "ci completed step=%s status=%s elapsed=%s completed=%d/%d\n", r.r.Name, r.r.Status, r.r.Duration.Round(time.Millisecond), complete, n)
		if err := checkpoint(reports); err != nil {
			stepErr = errors.Join(stepErr, fmt.Errorf("checkpoint completed step %q: %w", p.Steps[r.i].Name, err))
			onlyExecutionExpiry = false
			fatal = true
			cancel()
		}
		if r.err != nil {
			stepErr = errors.Join(stepErr, fmt.Errorf("CI step %q: %w", p.Steps[r.i].Name, r.err))
			if _, ok := r.err.(*executionExpiry); !ok {
				onlyExecutionExpiry = false
			}
		}
		if r.err != nil {
			failed = true
			var integrity *reuseIntegrityError
			if p.FailFastEnabled() || errors.As(r.err, &integrity) {
				fatal = true
				cancel()
			}
		}
	}
	if failed || fatal || ctx.Err() != nil {
		for i := range reports {
			if reports[i].Status == "pending" {
				reports[i].Status = "skipped"
			}
		}
		if ctx.Err() != nil {
			if stepErr != nil && onlyExecutionExpiry && context.Cause(ctx) == errDirectExecution {
				return reports, &executionExpiry{errors.Join(stepErr, ctx.Err())}
			}
			return reports, errors.Join(stepErr, ctx.Err())
		}
		return reports, errors.Join(stepErr, errCIStepFailed)
	}
	return reports, nil
}

func runStep(ctx context.Context, root string, step config.CIStep, inherited []string, workers int, source string, out io.Writer, startedAt time.Time) (r StepReport, ret error) {
	r.Name = step.Name
	r.Status = "running"
	r.StartedAt = startedAt
	defer func() {
		r.FinishedAt = time.Now()
		r.Duration = r.FinishedAt.Sub(r.StartedAt)
		if ret == nil {
			r.Status = "succeeded"
		} else if errors.Is(ret, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			r.Status = "timed_out"
		} else if errors.Is(ret, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			r.Status = "canceled"
		} else {
			r.Status = "failed"
		}
		if ret != nil {
			r.Error = ret.Error()
			_, r.LaunchFailed = errors.AsType[*launchFailedError](ret)
		}
	}()
	workdir := root
	if step.Workdir != "" {
		workdir = filepath.Join(root, step.Workdir)
		if filepath.IsAbs(step.Workdir) {
			workdir = step.Workdir
		}
		rel, e := filepath.Rel(root, workdir)
		if e != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return r, errors.New("step workdir escapes root")
		}
	}
	canonicalWorkdir, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		return r, fmt.Errorf("canonicalize step workdir: %w", err)
	}
	rel, err := filepath.Rel(root, canonicalWorkdir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return r, errors.New("step workdir escapes root")
	}
	workdir = canonicalWorkdir
	if step.HostSlot {
		// Take the host-wide slot before the step budget is armed below, so
		// queueing for the slot never consumes the declared step timeout.
		slotCtx, release, err := acquireStepSlot(ctx, root, step, out, &r)
		if err != nil {
			return r, err
		}
		ctx = slotCtx
		defer func() { ret = errors.Join(ret, release()) }()
	}
	stepCtx := ctx
	var cancel context.CancelFunc
	if step.Timeout != "" {
		d, e := time.ParseDuration(step.Timeout)
		if e != nil {
			return r, e
		}
		stepCtx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	if probe, ok := ctx.Value(stepDeadlineProbeKey{}).(func(string, time.Time)); ok {
		armed, _ := stepCtx.Deadline()
		probe(step.Name, armed)
	}
	// The step budget is min(step.timeout, DVA_DEADLINE) through stepCtx; the
	// receipt records the external value beside the step's own budget.
	if ext := deadline.FromContext(stepCtx); ext != nil {
		r.ExternalDeadline = ext.Value
	}
	if step.OCI != nil {
		r.OCI, ret = runOCIStep(stepCtx, root, step, out)
		return r, ret
	}
	r.Workdir = workdir
	run, env, budget := nativeBudget(step, inherited, workers, source)
	cmd := exec.Command("/bin/sh", "-eu", "-c", run)
	cmd.Dir = workdir
	cmd.Env = setCIEnvironment(env, "DVA_CI_STEP_NAME", step.Name)
	r.WorkerBudget = budget
	probe := nodeProbe(budget)
	if probe.Directory != "" {
		defer func() {
			if err := os.RemoveAll(probe.Directory); err != nil {
				ret = errors.Join(ret, err)
			}
		}()
	}
	cmd.Env = setCIEnvironment(cmd.Env, "DVA_NODE_WORKER_DIR", probe.Directory)
	var childScope *compositionScope
	var lockState string
	if step.ChildCI != "" {
		runtime, ok := ctx.Value(compositionRuntimeKey{}).(compositionRuntime)
		if !ok {
			return r, compositionFailure("scope", "opt-in step requires its owning CI execution")
		}
		deadline, bounded := stepCtx.Deadline()
		if !bounded || !time.Now().Before(deadline) {
			return r, compositionFailure("deadline", "opt-in step requires a live finite deadline")
		}
		if r.WorkerBudget == nil {
			return r, compositionFailure("jobs", "opt-in step requires valid numeric worker limits")
		}
		jobs := max(r.WorkerBudget.ToolJobs, r.WorkerBudget.CargoBuildJobs, r.WorkerBudget.RustTestThreads)
		ancestry := append(append([]compositionFrame(nil), runtime.ancestry...), compositionFrame{RunID: runtime.id, Root: root, Step: step.Name})
		if len(ancestry) > maxCompositionDepth {
			return r, compositionFailure("depth", "maximum composition depth reached")
		}
		grant := compositionGrant{Version: 1, Ancestry: ancestry, Deadline: deadline.UTC().Format(time.RFC3339Nano), JobsLimit: jobs, LockState: runtime.state, Fresh: runtime.fresh}
		grant.WorkerDefaults = map[string]string{}
		for key, source := range map[string]string{"CARGO_BUILD_JOBS": r.WorkerBudget.CargoBuildJobsSource, "RUST_TEST_THREADS": r.WorkerBudget.RustTestThreadsSource} {
			if source != "step.environment" && source != "inherited.environment" {
				grant.WorkerDefaults[key] = environmentValue(cmd.Env, key)
			}
		}
		scope := scopeFor(runtime.state, ancestry[len(ancestry)-1])
		if err := scope.createGrant(grant); err != nil {
			return r, err
		}
		childScope, lockState = &scope, runtime.state
		encoded, err := json.Marshal(grant)
		if err != nil {
			return r, err
		}
		cmd.Env = compositionEnvironment(cmd.Env, string(encoded))
		r.CompositionBudget = &CompositionBudget{Deadline: grant.Deadline, JobsLimit: jobs}
	}
	if r.WorkerBudget != nil {
		_, _ = fmt.Fprintf(out, "ci step %s tool_jobs=%d source=%s cargo_build_jobs=%d source=%s rust_test_threads=%d source=%s dva_ci_jobs=%d\n", step.Name, r.WorkerBudget.ToolJobs, r.WorkerBudget.Source, r.WorkerBudget.CargoBuildJobs, r.WorkerBudget.CargoBuildJobsSource, r.WorkerBudget.RustTestThreads, r.WorkerBudget.RustTestThreadsSource, r.WorkerBudget.DVAJobs)
	}
	var watch *outputWatch
	if step.ChildCI == "" {
		watch = newOutputWatch(out, step.Name, 3*time.Minute, 30*time.Second)
		cmd.Stdout, cmd.Stderr = watch, watch
	} else {
		cmd.Stdout, cmd.Stderr = out, out
	}
	cmd.Stdin = nil
	// A background descendant retaining the output pipes must not keep Wait
	// blocked after its parent exited. The group is cleaned on every wait path.
	cmd.WaitDelay = time.Second
	if err := stepCtx.Err(); err != nil {
		if childScope != nil {
			err = errors.Join(err, childScope.drain(stepCtx, lockState, true, nil))
		}
		return r, err
	}
	resourceStart := time.Now()
	if err := startResourceProcess(stepCtx, cmd); err != nil {
		if childScope != nil {
			err = errors.Join(err, childScope.drain(stepCtx, lockState, true, nil))
		}
		return r, err
	}
	if watch != nil {
		watch.start()
		defer func() { r.OutputObservation = watch.stop() }()
	}
	pid := cmd.Process.Pid
	defer observeResourceCleanup(stepCtx, pid)
	var signaledAt time.Time
	signalWork := func() {
		if signaledAt.IsZero() {
			signaledAt = time.Now()
			signalCompositionGroup(pid)
		}
	}
	waited := make(chan error, 1)
	go func() { waited <- waitResourceProcess(stepCtx, cmd, resourceStart, step.Name, probe) }()
	select {
	case err := <-waited:
		if exit, ok := err.(*exec.ExitError); ok && exit.ExitCode() > 0 && exit.ExitCode() < 124 && stepCtx.Err() == nil && childScope == nil {
			if slices.Contains(step.UnverifiedExitCodes, exit.ExitCode()) {
				r.UnverifiedExitCode = exit.ExitCode()
			}
			err = checkExit{err}
		}
		if childScope != nil {
			err = errors.Join(err, childScope.drain(stepCtx, lockState, err != nil || stepCtx.Err() != nil, signalWork))
		}
		cleanupGroup(pid)
		r.OSWaitResources = observeOSWaitResources(cmd.ProcessState)
		return r, err
	case <-stepCtx.Done():
		var cleanupErr error
		if childScope != nil {
			cleanupErr = childScope.drain(stepCtx, lockState, true, signalWork)
			finishCompositionGroup(pid, waited, signaledAt)
		} else if context.Cause(stepCtx) == errDirectExecution {
			// A completed command can race the timer. Keep its real result
			// rather than certifying an interruption after it already exited.
			select {
			case err := <-waited:
				cleanupGroup(pid)
				r.OSWaitResources = observeOSWaitResources(cmd.ProcessState)
				return r, errors.Join(context.Cause(stepCtx), err)
			default:
			}
			interrupted := interruptExecution(cmd, waited)
			r.OSWaitResources = observeOSWaitResources(cmd.ProcessState)
			if interrupted {
				return r, &executionExpiry{context.DeadlineExceeded}
			}
			return r, context.DeadlineExceeded
		} else {
			terminateProcessGroup(pid, waited)
		}
		r.OSWaitResources = observeOSWaitResources(cmd.ProcessState)
		return r, errors.Join(context.Cause(stepCtx), cleanupErr)
	}
}

func runID() (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}

func stepWorkerBudget(p config.CIProfile, inherited []string) (int, string) {
	workers, source := toolWorkerBudget(p, availableCPUs())
	if limit, err := strconv.Atoi(environmentValue(inherited, "DVA_RESOURCE_WORKER_LIMIT")); err == nil && limit > 0 && workers > limit {
		workers, source = limit, "admission"
	}
	return workers, source
}
