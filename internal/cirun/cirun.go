// Package cirun runs a CI profile without changing the caller's process state.
// It provides conservative Go and Rust worker defaults through environment
// variables. Tools which ignore these variables own their internal concurrency.
package cirun

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

var errDeviceHeld = errors.New("CI held after admission")

func Run(parent context.Context, opts Options) (report Report, retErr error) {
	if w := opts.directWait; w != nil {
		w.attempts++
	}
	defer func() {
		if retErr != nil {
			if report.Status == "" || report.Status == "running" || report.Status == "succeeded" || report.Status == "skipped" {
				report.Status = "failed"
			}
			report.Error = retErr.Error()
		}
	}()
	if opts.ProfileName == "" {
		return report, errors.New("ci profile name is required")
	}
	if opts.Contract != "" && opts.Contract != config.StandardCIContract {
		return report, fmt.Errorf("unsupported CI contract %q", opts.Contract)
	}
	if opts.Contract == config.StandardCIContract && (opts.Entrypoint == "" || (opts.Scope != "full" && opts.Scope != "partial")) {
		return report, errors.New("standard CI evidence requires entrypoint and full or partial scope")
	}
	releaseWorktree, err := acquireCIWorktree(opts.Root)
	if err != nil {
		return report, err
	}
	defer releaseWorktree()
	// DVA_DEADLINE: refused before anything starts, else bounds the whole run.
	parent, cancelExternal, err := bindExternalDeadline(parent, &opts)
	if err != nil {
		return report, err
	}
	defer cancelExternal()
	declared := &config.Config{CI: &config.CIConfig{Profiles: map[string]config.CIProfile{opts.ProfileName: opts.Profile}}}
	resolved, resolveErr := declared.ResolveCIProfile(opts.ProfileName)
	if resolveErr != nil {
		return report, resolveErr
	}
	opts.Profile = resolved
	provenance, err := receiptProvenance(opts)
	if err != nil {
		return report, err
	}
	if len(opts.Profile.ExternalGitInputs) > 0 && (!opts.deviceManaged || opts.deviceCheck == nil) {
		return report, errors.New("external_git_inputs requires a measurable managed direct CI run")
	}
	if err := refuseHeldHostSlot(opts); err != nil {
		return report, err
	}
	bridge, err := resolveHostSlotBridge(opts)
	if err != nil {
		return report, err
	}
	opts.Env = setCIEnvironment(opts.Env, "DVA_RESOURCE_WORKER_LIMIT", "")
	var admissionAttempt *Report
	var admissionState string
	var admissionFinalWritten bool
	var waitingLock *os.File
	defer func() {
		if waitingLock != nil {
			path := waitingLock.Name()
			if errors.Join(unlock(waitingLock), waitingLock.Close()) != nil && opts.directWait != nil {
				opts.directWait.cleanupUncertain = true
				opts.directWait.expired = nil
				opts.directWait.pressureHold = nil
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				if opts.directWait != nil {
					opts.directWait.cleanupUncertain = true
					opts.directWait.expired = nil
					opts.directWait.pressureHold = nil
				}
				_, _ = fmt.Fprintf(queueWarnings(opts), "ci warning: remove waiting receipt lock: %v\n", err)
			}
		}
	}()
	defer func() {
		if admissionAttempt == nil || admissionFinalWritten {
			return
		}
		attempt := *admissionAttempt
		if report.ID == attempt.ID {
			attempt = report
		}
		attempt.FinishedAt = time.Now()
		attempt.Duration = attempt.FinishedAt.Sub(attempt.StartedAt)
		if opts.directWait != nil && retErr != nil {
			opts.directWait.classify(parent, &attempt, &retErr)
		}
		switch {
		case errors.Is(retErr, context.DeadlineExceeded):
			attempt.Status = "timed_out"
		case errors.Is(retErr, context.Canceled):
			attempt.Status = "canceled"
		default:
			attempt.Status = "failed"
		}
		if retErr != nil {
			attempt.Error = retErr.Error()
			if attempt.Admission != nil && attempt.Admission.Outcome == "waiting" {
				attempt.Admission.Outcome = attempt.Status
			}
		}
		if report.ID == attempt.ID {
			report = attempt
		}
		if err := writeReport(admissionState, attempt); err != nil {
			retErr = errors.Join(retErr, fmt.Errorf("record admission attempt: %w", err))
		}
	}()
	var cleanupTracker *resourceCleanupTracker
	var finishAdmission func() error
	var unconfiguredAdmission *AdmissionObservation
	var heldObservation *AdmissionObservation
	var limitedLight bool
	if held := opts.HeldLease; held != nil {
		limitedLight = held.limitedLight && held.Class == "light" && held.WorkerCap == 1
		heldObservation, err = applyHeldLease(&opts, held)
		if err != nil {
			return report, err
		}
		cleanupTracker = &resourceCleanupTracker{lease: held.Lease, origin: held.origin, workerCap: held.WorkerCap}
	} else if admission := opts.Profile.Admission; admission != nil {
		policyPath, present := lookupCIEnvironment(opts.Env, "DVA_RESOURCE_POLICY")
		if !present && admission.Mode == "when-policy-configured" {
			unconfiguredAdmission = &AdmissionObservation{Class: admission.Class, Priority: admission.Priority, Outcome: "not_configured"}
		} else {
			if os.Getenv("DVA_RESOURCE_SUPERVISED") != "" || environmentValue(opts.Env, "DVA_RESOURCE_SUPERVISED") != "" || os.Getenv(parentRunEnv) != "" || environmentValue(opts.Env, parentRunEnv) != "" {
				return report, errors.New("nested resource admission is unsupported")
			}
			root, rootErr := filepath.EvalSymlinks(opts.Root)
			if rootErr != nil {
				return report, fmt.Errorf("canonicalize ci root: %w", rootErr)
			}
			root, rootErr = filepath.Abs(root)
			if rootErr != nil {
				return report, rootErr
			}
			admissionState, rootErr = stateDirectory(opts.StateDir)
			if rootErr != nil {
				return report, rootErr
			}
			if rootErr = os.MkdirAll(admissionState, 0700); rootErr != nil {
				return report, rootErr
			}
			admissionState, rootErr = filepath.Abs(admissionState)
			if rootErr != nil {
				return report, rootErr
			}
			admissionState, rootErr = filepath.EvalSymlinks(admissionState)
			if rootErr != nil {
				return report, rootErr
			}
			attemptID, rootErr := runID()
			if rootErr != nil {
				return report, rootErr
			}
			waitingLock, rootErr = holdWaitingLock(admissionState, attemptID)
			if rootErr != nil {
				return report, fmt.Errorf("acquire waiting receipt lock: %w", rootErr)
			}
			admissionAttempt = &Report{Provenance: provenance, Request: opts.Request, ID: attemptID, Root: root, Profile: opts.ProfileName, Subproject: opts.Subproject, Status: "waiting", StartedAt: time.Now(), Fresh: opts.Fresh || opts.Profile.Fresh, Admission: &AdmissionObservation{Class: admission.Class, Priority: admission.Priority, Outcome: "waiting", WaitingLock: true}}
			applyCIContractEvidence(admissionAttempt, opts)
			// Waiting may be the only receipt. Resolve clone identity before the
			// first write, without creating step event directories before admission.
			if repositoryID, name, err := repositoryIdentity(parent, root); err == nil {
				admissionAttempt.Observability = newObservability("")
				admissionAttempt.Observability.RepositoryLocalID = repositoryID
				admissionAttempt.Observability.RepositoryName = name
			}
			report = *admissionAttempt
			if rootErr = writeReport(admissionState, report); rootErr != nil {
				return report, fmt.Errorf("record waiting admission: %w", rootErr)
			}
			if !present {
				return report, errors.New("no resource policy: this profile requires admission; set DVA_RESOURCE_POLICY to an absolute policy path")
			}
			if policyPath == "" {
				return report, errors.New("DVA_RESOURCE_POLICY is explicitly empty: set it to an absolute policy path")
			}
			p, digest, err := resourceadmission.ReadPolicy(policyPath)
			if err != nil {
				return report, err
			}
			dir, err := resourceadmission.DefaultDirectory()
			if err != nil {
				return report, err
			}
			if opts.resourceDirectory != "" {
				dir = opts.resourceDirectory
			}
			wait, err := time.ParseDuration(admission.WaitTimeout)
			if err != nil {
				return report, err
			}
			share := resourceadmission.Share{}
			if opts.QueueShare {
				share = resourceadmission.Share{Pool: resourceadmission.QueuePool, Cores: resourceadmission.QueueCores(admission.Class, admission.DeclaredCores())}
			}
			waitParent := parent
			if w := opts.directWait; w != nil {
				waitParent = w.ctx
				if waitParent.Err() != nil {
					return report, context.Cause(waitParent)
				}
			}
			waitCtx, cancelWait := context.WithTimeout(waitParent, wait)
			if opts.deviceManaged || opts.QueueShare {
				deviceStart := time.Now()
				limitedLight, err = waitDevice(waitCtx, opts)
				deviceWait := time.Since(deviceStart).String()
				admissionAttempt.Admission.DeviceWaitDuration = &deviceWait
				if err != nil {
					cancelWait()
					return report, err
				}
				share.RequireIdle = limitedLight
				share.InteractiveWarning = limitedLight && opts.canShareLightWarning()
			}
			share.Origin = ResourceOrigin(opts.Root, opts.ProfileName, "ci")
			if admissionAttempt.Observability != nil {
				share.Origin.RepositoryID = admissionAttempt.Observability.RepositoryLocalID
			}
			opts.directWait.phase("admission")
			var lease *resourceadmission.Lease
			var slot *resourceadmission.ShortSlot
			var observation *AdmissionObservation
			if opts.shortLane && !opts.QueueShare {
				limitedLight = true
				slot, observation, err = shortAdmission(waitCtx, dir, digest, admission.Class, admission.Priority, outputOrDiscard(opts.Output))
			} else {
				lease, observation, err = admissionWait(waitCtx, dir, p, digest, admission.Class, admission.Priority, share, "profile", outputOrDiscard(opts.Output))
			}
			if err != nil {
				opts.directWait.observeExpiry(waitCtx, err)
			}
			cancelWait()
			observation.WaitingLock = true
			observation.DeviceWaitDuration = admissionAttempt.Admission.DeviceWaitDuration
			admissionAttempt.Admission = observation
			report = *admissionAttempt
			if err != nil {
				return report, err
			}
			admissionExecutionStart := time.Now()
			cleanupTracker = &resourceCleanupTracker{lease: lease}
			finishAdmission = func() error {
				duration := time.Since(admissionExecutionStart).String()
				observation.ExecutionDuration = &duration
				if slot != nil {
					return finishShort(slot, cleanupTracker, observation)
				}
				if cleanupTracker.isUncertain() {
					observation.Outcome = "quarantined"
					return errors.Join(fmt.Errorf("resource lease %s quarantined: process group cleanup unconfirmed", lease.ID()), lease.Quarantine())
				}
				releaseCtx, cancelRelease := context.WithTimeout(context.Background(), time.Second)
				defer cancelRelease()
				err := lease.Complete(releaseCtx)
				if err != nil {
					observation.Outcome = "failed"
				} else {
					observation.Outcome = "completed"
				}
				return err
			}
			defer func() {
				if finishAdmission != nil {
					if releaseErr := finishAdmission(); releaseErr != nil {
						retErr = errors.Join(retErr, releaseErr)
					}
				}
			}()
			if err := writeReport(admissionState, report); err != nil {
				return report, fmt.Errorf("record acquired admission: %w", err)
			}
			opts.Env = setCIEnvironment(opts.Env, "DVA_RESOURCE_SUPERVISED", "1")
			total := p.WorkerLimit(admission.Class, admission.Priority, share.Cores)
			if limitedLight {
				total = 1
			}
			applyWorkerTotal(&opts, total)
		}
	}
	ctx := parent
	if opts.deviceManaged || opts.QueueShare || opts.HeldLease != nil {
		if reason, critical := pressureProbe(ctx); reason != "" && (critical || !limitedLight || reason != memoryWarning) {
			hold := fmt.Errorf("%w: %s", errDeviceHeld, reason)
			if w := opts.directWait; w != nil && w.attempts == 1 && opts.deviceCheck != nil &&
				opts.ProfileName == "dev" && opts.deviceManaged && !opts.QueueShare && finishAdmission != nil {
				w.pressureHold = hold
			}
			return report, hold
		}
		var stop context.CancelCauseFunc
		ctx, stop = context.WithCancelCause(ctx)
		done := make(chan struct{})
		go monitorDevice(ctx, stop, done)
		defer func() {
			stop(nil)
			<-done
		}()
	}
	if bridge != nil {
		ctx = context.WithValue(ctx, hostSlotBridgeKey{}, bridge)
	}
	if cleanupTracker != nil {
		ctx = context.WithValue(ctx, resourceCleanupKey{}, cleanupTracker)
	}
	if opts.Profile.Timeout != "" && opts.directWait == nil {
		d, err := time.ParseDuration(opts.Profile.Timeout)
		if err != nil {
			return report, fmt.Errorf("profile timeout: %w", err)
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	if opts.Root == "" {
		return report, errors.New("ci root is required")
	}
	root, err := filepath.EvalSymlinks(opts.Root)
	if err != nil {
		return report, fmt.Errorf("canonicalize ci root: %w", err)
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return report, err
	}
	if len(opts.Profile.Steps) == 0 {
		return report, errors.New("ci profile has no steps")
	}
	state, err := stateDirectory(opts.StateDir)
	if err != nil {
		return report, err
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return report, err
	}
	state, err = filepath.Abs(state)
	if err != nil {
		return report, err
	}
	state, err = filepath.EvalSymlinks(state)
	if err != nil {
		return report, err
	}
	var id string
	if admissionAttempt != nil {
		id = admissionAttempt.ID
	} else {
		id, err = runID()
		if err != nil {
			return report, err
		}
	}
	// A step's declared reuse inputs need not include the sibling lock.
	fresh := opts.Fresh || opts.Profile.Fresh || opts.prepareSiblings != nil
	startedAt := time.Now()
	observation := unconfiguredAdmission
	if heldObservation != nil {
		observation = heldObservation
	}
	if admissionAttempt != nil {
		startedAt, observation = admissionAttempt.StartedAt, admissionAttempt.Admission
	}
	report = Report{Provenance: provenance, ID: id, Root: root, Profile: opts.ProfileName, Subproject: opts.Subproject, Status: "running", StartedAt: startedAt, LogPath: filepath.Join(state, "logs", id+".log"), Fresh: fresh, Admission: observation, Request: opts.Request}
	applyCIContractEvidence(&report, opts)
	if admissionAttempt != nil {
		report.Observability = admissionAttempt.Observability
	}
	report.ExternalDeadline = externalDeadlineReport(ctx, nil)
	if err := os.MkdirAll(filepath.Dir(report.LogPath), 0o700); err != nil {
		return report, err
	}
	// Lock state is shared even when receipts use a custom directory.
	lockState, err := stateDirectory("")
	if err != nil {
		return report, err
	}
	if opts.lockDirectory != "" {
		lockState = opts.lockDirectory
	}
	if err := os.MkdirAll(lockState, 0o700); err != nil {
		return report, err
	}
	lockState, err = filepath.Abs(lockState)
	if err != nil {
		return report, err
	}
	lockState, err = filepath.EvalSymlinks(lockState)
	if err != nil {
		return report, err
	}
	parentValue, present := os.LookupEnv(parentRunEnv)
	if !present {
		parentValue = environmentValue(opts.Env, parentRunEnv)
	}
	grantValue, composing := compositionGrantValue(opts.Env)
	var grant *compositionGrant
	var boundedWorkers *compositionWorkers
	var locks heldLocks
	if composing {
		grant, err = admitComposition(lockState, root, parentValue, grantValue, time.Now(), nil)
		if err == nil {
			opts.Env = compositionWorkerEnvironment(opts.Env, *grant, opts.WorkerEnvironment)
			workers, budgetErr := constrainCompositionWorkers(opts.Profile, opts.Env, grant.JobsLimit, availableCPUs())
			err = budgetErr
			boundedWorkers = &workers
		}
		if err == nil {
			deadline, _ := compositionDeadline(grant.Deadline) // validated by admission
			var cancel context.CancelFunc
			ctx, cancel = withGrantDeadline(ctx, deadline)
			defer cancel()
			locks, grant, err = acquireComposition(ctx, lockState, root, id, state, parentValue, grantValue, opts.Profile.Locks)
		}
	} else {
		err = checkParent(lockState, parentValue)
		if err == nil {
			locks, err = acquire(lockState, root, id, opts.Profile.Locks...)
		}
	}
	if err != nil {
		if busy, ok := errors.AsType[*BusyError](err); ok {
			// This identifies an existing owner, not a new execution of this profile.
			report = Report{ID: busy.ActiveRunID, Status: "busy", Error: err.Error(), Conflict: &busy.Conflict}
		}
		return report, err
	}
	opts.WaitReporter.end()
	if grant != nil && grant.Fresh {
		fresh, report.Fresh = true, true
	}
	report.Observability = prepareObservability(state, id, opts.ProfileName, opts.Profile)
	if admissionAttempt != nil && admissionAttempt.Observability != nil {
		report.Observability.RepositoryLocalID = admissionAttempt.Observability.RepositoryLocalID
		report.Observability.RepositoryName = admissionAttempt.Observability.RepositoryName
	} else if repositoryID, name, err := repositoryIdentity(ctx, root); err == nil {
		report.Observability.RepositoryLocalID = repositoryID
		report.Observability.RepositoryName = name
	}
	stopMonitor := func() {}
	if grant != nil {
		last := grant.Ancestry[len(grant.Ancestry)-1]
		report.Parent = &CompositionParent{RunID: last.RunID, Root: last.Root, Step: last.Step}
		report.CompositionDepth = len(grant.Ancestry)
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		done := monitorComposition(ctx, cancel, lockState, *grant)
		stopMonitor = func() { cancel(context.Canceled); <-done }
	}
	compositionCleaned := false
	receiptWritten := false
	finishComposition := func() {
		if compositionCleaned {
			return
		}
		compositionCleaned = true
		runCause := context.Cause(ctx)
		externalDeadline := externalDeadlineReport(ctx, retErr)
		stopMonitor()
		if grant != nil {
			if report.FinishedAt.IsZero() {
				report.FinishedAt = time.Now()
				report.Duration = report.FinishedAt.Sub(report.StartedAt)
			}
			if report.Status == "" || report.Status == "running" {
				switch {
				case errors.Is(retErr, context.DeadlineExceeded) || errors.Is(runCause, context.DeadlineExceeded):
					report.Status = "timed_out"
				case errors.Is(retErr, context.Canceled) || errors.Is(runCause, context.Canceled):
					report.Status = "canceled"
				case retErr != nil:
					report.Status = "failed"
				default:
					report.Status = "failed"
					retErr = errors.New("composition run ended before a terminal result was recorded")
					report.Error = retErr.Error()
				}
			}
			if retErr != nil {
				report.Error = retErr.Error()
			}
			report.ExternalDeadline = externalDeadline
			completeCIContractEvidence(&report)
			if !receiptWritten {
				if err := writeReport(state, report); err != nil {
					retErr = errors.Join(retErr, fmt.Errorf("record ci report before composition completion: %w", err))
					report.Status = "failed"
					report.Error = retErr.Error()
					if report.Satisfied != nil {
						passed := false
						report.Satisfied = &passed
					}
					if retryErr := writeReport(state, report); retryErr == nil {
						receiptWritten = true
					} else {
						retErr = errors.Join(retErr, fmt.Errorf("retry ci report before composition completion: %w", retryErr))
						report.Error = retErr.Error()
					}
				} else {
					receiptWritten = true
				}
			}
			if receiptWritten {
				scope := scopeFor(lockState, grant.Ancestry[len(grant.Ancestry)-1])
				var publicationErr error
				retErr, publicationErr = finalizeCompositionChildReport(scope, state, &report, retErr)
				if publicationErr != nil {
					if err := writeReport(state, report); err != nil {
						retErr = errors.Join(retErr, fmt.Errorf("record failed ci report after composition publication: %w", err))
						report.Error = retErr.Error()
						if removeErr := os.Remove(filepath.Join(state, report.ID+".json")); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
							retErr = errors.Join(retErr, fmt.Errorf("remove stale ci report after failed composition publication: %w", removeErr))
						}
					}
				}
			}
		}
		if err := locks.releaseChecked(); err != nil && opts.directWait != nil {
			opts.directWait.cleanupUncertain = true
		}
	}
	defer finishComposition()
	executionParent := ctx
	if w := opts.directWait; w != nil {
		w.stop()
		if cause := context.Cause(w.ctx); cause != context.Canceled {
			return report, cause
		}
		d, err := time.ParseDuration(opts.Profile.Timeout)
		if err != nil {
			return report, err
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, d, errDirectExecution)
		defer cancel()
	}
	log, err := os.OpenFile(report.LogPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return report, err
	}
	closed := false
	defer func() {
		if !closed {
			retErr = errors.Join(retErr, log.Close())
		}
	}()
	writer := &lockedWriter{w: io.MultiWriter(log, outputOrDiscard(opts.Output))}
	if report.Observability.EventsStatus != "available" {
		_, _ = fmt.Fprintf(writer, "ci observability degraded: %s\n", report.Observability.EventsError)
	}
	if err := writeReport(state, report); err != nil {
		return report, fmt.Errorf("record running ci receipt: %w", err)
	}
	warningCtx, stopWarnings := context.WithCancel(ctx)
	defer stopWarnings()
	warnDone := make(chan struct{})
	if opts.Profile.WarnAfter != "" {
		if d, e := time.ParseDuration(opts.Profile.WarnAfter); e == nil {
			go func() { defer close(warnDone); warn(warningCtx, writer, d, id) }()
		} else {
			return report, fmt.Errorf("profile warn_after: %w", e)
		}
	} else {
		close(warnDone)
	}
	report.Attestation, retErr = fingerprint(ctx, root)
	if retErr == nil && opts.prepareSiblings != nil {
		if cleanupTracker == nil || opts.HeldLease == nil {
			retErr = errors.New("sibling preparation requires a held queue lease")
		} else {
			retErr = opts.prepareSiblings(ctx)
			if cleanupTracker.isUncertain() {
				retErr = errors.Join(retErr, errors.New("sibling preparation cleanup unconfirmed"))
			}
		}
	}
	if retErr == nil && opts.deviceCheck != nil {
		retErr = opts.deviceCheck(ctx, report.Attestation)
	}
	if retErr == nil {
		parentInfo, marshalErr := json.Marshal(parentRun{ID: id, Root: root})
		if marshalErr != nil {
			return report, marshalErr
		}
		env := append(subprojectEnv(opts.Env, opts.Subproject), parentRunEnv+"="+string(parentInfo))
		externalGitVerified := ""
		if len(opts.Profile.ExternalGitInputs) > 0 {
			externalGitVerified = "1"
		}
		env = setCIEnvironment(env, config.CIExternalGitVerifiedEnv, externalGitVerified)
		env = setCIEnvironment(env, config.CIStagedHeadEnv, opts.stagedHead)
		env = setCIEnvironment(env, "DVA_CI_RUN_ID", id)
		env = setCIEnvironment(env, "DVA_CI_EVENTS_DIR", report.Observability.EventsDir)
		freshValue := "0"
		if fresh {
			freshValue = "1"
		}
		env = setCIEnvironment(env, config.CIFreshEnv, freshValue)
		checkpoint := func(steps []StepReport) error {
			report.Steps = append([]StepReport(nil), steps...)
			report.NativeStages = collectNativeStages(report.Observability.EventsDir, report.ID, ciProfileStepNames(opts.Profile))
			return writeReport(state, report)
		}
		snapshot := func(steps []StepReport) error {
			report.Steps = append([]StepReport(nil), steps...)
			report.NativeStages = collectNativeStages(report.Observability.EventsDir, report.ID, ciProfileStepNames(opts.Profile))
			if report.NativeStages.CollectionStatus != "available" {
				_, _ = fmt.Fprintf(writer, "ci native snapshot warning: collection status=%s\n", report.NativeStages.CollectionStatus)
			}
			return writeReport(state, report)
		}
		executionCtx := context.WithValue(ctx, ociScopeKey{}, ociScope{state: state, runID: id})
		executionCtx = context.WithValue(executionCtx, reuseRuntimeKey{}, reuseRuntime{runID: id, fresh: fresh, location: &reuseLocation{}})
		runtime := compositionRuntime{id: id, root: root, state: lockState, profile: opts.ProfileName, workers: boundedWorkers, fresh: fresh}
		if grant != nil {
			runtime.ancestry = append([]compositionFrame(nil), grant.Ancestry...)
		}
		executionCtx = context.WithValue(executionCtx, compositionRuntimeKey{}, runtime)
		report.Observability.HostBefore = captureExecutionHost()
		profile := executionProfile(opts)
		if cleanRetryInput(report) && profile.MaxParallel <= 1 {
			executionCtx = context.WithValue(executionCtx, retryStepsKey{}, retryPlan{report.Attestation.Before, resumeSteps(opts.previousAttempt, report, profile)})
		}
		report.Steps, retErr = execute(executionCtx, root, profile, env, writer, checkpoint, snapshot)
		report.Observability.HostAfter = captureExecutionHost()
	}
	// Capture a terminal snapshot even when execute returned an error or context
	// cancellation. This observation is diagnostic and does not affect retErr.
	if report.Observability != nil {
		report.NativeStages = collectNativeStages(report.Observability.EventsDir, report.ID, ciProfileStepNames(opts.Profile))
	}
	_, expired := retErr.(*executionExpiry)
	if finishAdmission != nil {
		releaseErr := finishAdmission()
		expired = expired && releaseErr == nil
		retErr = errors.Join(retErr, releaseErr)
		finishAdmission = nil
	}
	if heldObservation != nil && cleanupTracker.isUncertain() {
		// The drain quarantines the lease; the receipt says so.
		report.CleanupUncertain = true
		heldObservation.Outcome = "quarantined"
	}
	attestCtx := ctx
	if expired && opts.deviceCheck != nil && opts.ProfileName == "dev" && executionParent.Err() == nil {
		// The profile clock stopped the command. Measure the same inputs
		// under the still-live caller, pressure and total limits.
		var stop context.CancelFunc
		attestCtx, stop = context.WithTimeout(executionParent, 10*time.Second)
		defer stop()
	} else if ctx.Err() != nil && opts.Request != nil && opts.Request.RetryKey != "" && !report.CleanupUncertain {
		// Cancellation ends execution, but a bounded read still has to confirm
		// that the completed checks used unchanged Git inputs.
		var stop context.CancelFunc
		attestCtx, stop = context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer stop()
	}
	after, _, attestErr := fingerprintInputs(attestCtx, root)
	retErr = errors.Join(retErr, attestErr)
	confirmed := false
	if opts.deviceCheck != nil && attestErr == nil && (retErr == nil || expired) {
		// An index-only change or a moved comparison ref can leave file bytes intact.
		current := report.Attestation
		current.Before = after
		current.Commit, current.Dirty, attestErr = sourceCommit(attestCtx, root)
		if attestErr == nil {
			attestErr = opts.deviceCheck(attestCtx, current)
		}
		if attestErr != nil && retErr == nil {
			report.Status = "stale"
			retErr = fmt.Errorf("CI identity changed during execution: %v", attestErr)
		} else if expired {
			confirmed = attestErr == nil && attestCtx.Err() == nil && current.Dirty != nil && !*current.Dirty &&
				current.Commit == report.Attestation.Commit && after == report.Attestation.Before
			retErr = errors.Join(retErr, attestErr)
		}
	}
	if report.Attestation.Available {
		report.Attestation.After = after
		if report.Attestation.Before != after && retErr == nil {
			report.Status = "stale"
			retErr = errors.New("ci inputs changed during run")
		}
	}
	report.FinishedAt = time.Now()
	report.Duration = report.FinishedAt.Sub(report.StartedAt)
	stopWarnings()
	<-warnDone // no warning writer may outlive the log file.
	retErr = errors.Join(retErr, writer.err)
	if report.Status == "running" {
		if retErr == nil {
			checks := report.Steps
			if opts.Request != nil && opts.Profile.QueuePrepare != nil && len(checks) > 0 {
				checks = checks[1:] // Preparation alone cannot attest to a passing check.
			}
			allSkipped := len(checks) > 0
			for _, step := range checks {
				if step.Status != "skipped" {
					allSkipped = false
					break
				}
			}
			if allSkipped {
				report.Status, report.SkipReason = "skipped", "no-applicable-steps"
			} else {
				report.Status = "succeeded"
			}
		} else if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			report.Status = "timed_out"
		} else if errors.Is(ctx.Err(), context.Canceled) {
			report.Status = "canceled"
		} else {
			report.Status = "failed"
		}
	}
	if e := log.Close(); e != nil {
		retErr = errors.Join(retErr, fmt.Errorf("close ci log: %w", e))
		report.Status = "failed"
	}
	closed = true
	if opts.directWait != nil && report.Status == "timed_out" && retErr != nil {
		if cause := context.Cause(ctx); cause == errDirectExecution {
			retErr = fmt.Errorf("execution_timeout: %w", retErr)
		} else if cause != nil && !errors.Is(retErr, cause) {
			retErr = errors.Join(cause, retErr)
		}
	}
	if retErr != nil {
		report.Error = retErr.Error()
	}
	report.ExternalDeadline = externalDeadlineReport(ctx, retErr)
	completeCIContractEvidence(&report)
	admissionFinalWritten = admissionAttempt != nil
	if e := writeReport(state, report); e != nil {
		if report.Status == "succeeded" || report.Status == "skipped" {
			report.Status = "failed"
		}
		if report.Satisfied != nil {
			passed := false
			report.Satisfied = &passed
		}
		report.Error = errors.Join(retErr, fmt.Errorf("record ci report: %w", e)).Error()
		retErr = errors.Join(retErr, fmt.Errorf("record ci report: %w", e))
	} else {
		receiptWritten = true
		if confirmed && writer.err == nil && executionParent.Err() == nil && report.Status == "timed_out" {
			opts.directWait.execution = retErr
		}
	}
	return report, retErr
}

// Expand only the detached execution graph. Keep the resolved profile immutable
// for request identity, joins and retries. All roots depend on preparation even
// when fail_fast is disabled.
func executionProfile(opts Options) config.CIProfile {
	p := opts.Profile
	if opts.Request == nil || p.QueuePrepare == nil {
		return p
	}
	steps := make([]config.CIStep, 1, len(p.Steps)+1)
	steps[0] = config.CIStep{Name: "queue-prepare", Run: *p.QueuePrepare}
	for _, step := range p.Steps {
		if len(step.DependsOn) == 0 {
			step.DependsOn = []string{steps[0].Name}
		}
		steps = append(steps, step)
	}
	p.Steps = steps
	return p
}

func writeReport(state string, r Report) error {
	// Annotate only the persisted copy. Scheduling and verdicts never consume this field.
	if r.Request != nil && !r.FinishedAt.IsZero() {
		r.ResourceCost = observedCost(r)
	}
	b, e := json.MarshalIndent(r, "", "  ")
	// Keep an otherwise readable receipt within readResultReceipt's size limit.
	if len(b) > 4<<20 && r.ResourceCost != nil {
		r.ResourceCost = nil
		b, e = json.MarshalIndent(r, "", "  ")
	}
	if e != nil {
		return e
	}
	tmp, e := os.CreateTemp(state, ".report-*")
	if e != nil {
		return e
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, e = tmp.Write(b); e == nil {
		e = tmp.Chmod(0o600)
	}
	if closeErr := tmp.Close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	if err := os.Rename(name, filepath.Join(state, r.ID+".json")); err != nil {
		return err
	}
	if !r.FinishedAt.IsZero() {
		noteLogChange(state, r.ID, r.Status)
	}
	return nil
}

func Status(dir string) ([]Report, error) {
	result, err := StatusForRoots(dir, nil, nil)
	return result.Reports, err
}

func liveReport(state, path string, r Report) (Report, error) {
	if r.Status == "waiting" && r.Admission != nil && r.Admission.WaitingLock {
		owner, err := lockOwner(state, "waiting", r.ID)
		if err != nil {
			return Report{}, fmt.Errorf("inspect waiting CI receipt %s: %w", r.ID, err)
		}
		if owner == r.ID {
			r.Admission.Liveness = "active"
		} else {
			// Re-read after the owner exits so a completed receipt wins over a
			// waiting snapshot read just before the lock was released.
			latest, err := os.ReadFile(path)
			if err != nil {
				return Report{}, err
			}
			var refreshed Report
			if err = json.Unmarshal(latest, &refreshed); err != nil {
				return Report{}, err
			}
			r = refreshed
			if r.Status == "waiting" && r.Admission != nil && r.Admission.WaitingLock {
				r.Status, r.Error = "stale", "waiting receipt has no active lock"
				r.Admission.Liveness = "stale"
				r.Duration = time.Since(r.StartedAt)
			}
		}
	} else if r.Status == "waiting" && r.Admission != nil {
		r.Admission.Liveness = "unknown"
	}
	if r.Status == "running" {
		active, err := receiptActive(state, r.Root, r.ID)
		if err != nil {
			return Report{}, fmt.Errorf("inspect CI receipt %s: %w", r.ID, err)
		}
		if !active {
			r.Status = "stale"
			r.Error = "running receipt has no active lock"
		}
	}
	if r.Status == "running" {
		r.Duration = time.Since(r.StartedAt)
	}
	return r, nil
}

func receiptActive(state, root, id string) (bool, error) {
	dirs := []string{state}
	shared, err := stateDirectory("")
	if err != nil {
		return false, err
	}
	if shared != state {
		dirs = append(dirs, shared)
	}
	for _, dir := range dirs {
		active, err := lockOwner(dir, "root", root)
		if err != nil {
			return false, err
		}
		if active != "" && active == id {
			return true, nil
		}
	}
	return false, nil
}

// maxLiveLog bounds the memory that reading one log takes.
const maxLiveLog = 256 << 20

// ReadLog returns the whole log of a run. A larger log, or one that is not a regular file, is an
// error.
func ReadLog(dir, id string) ([]byte, error) {
	if !safeID(id) {
		return nil, errors.New("invalid ci run id")
	}
	state, e := stateDirectory(dir)
	if e != nil {
		return nil, e
	}
	return readRegularLog(filepath.Join(state, "logs", id+".log"), maxLiveLog)
}
func safeID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Unavailable attestation reasons. A root inside an ignored path of an enclosing
// repository is a work tree whose ls-files lists nothing; its empty digest would
// claim unchanged inputs without having read any (ISSUE-531).
const (
	reasonNotGit   = "ci root is not inside a Git working tree"
	reasonNoInputs = "no Git inputs: the ci root has no tracked or unignored files"
)

// fingerprint attests the root's Git inputs. An available attestation also
// records the HEAD commit and whether those inputs differ from it (ISSUE-521);
// an unavailable one records neither, because the enclosing HEAD of an ignored
// or non-Git root does not describe what CI ran against.
func fingerprint(ctx context.Context, root string) (Attestation, error) {
	digest, inputs, e := fingerprintInputs(ctx, root)
	if e != nil {
		return Attestation{}, e
	}
	if digest == "" {
		return Attestation{Reason: reasonNotGit}, nil
	}
	if inputs == 0 {
		return Attestation{Reason: reasonNoInputs}, nil
	}
	a := Attestation{Available: true, Before: digest}
	a.Commit, a.Dirty, e = sourceCommit(ctx, root)
	return a, e
}

// sourceCommit returns HEAD and whether the root's subtree differs from it. An
// unborn HEAD has no commit, so neither value is recorded; any other failure to
// resolve HEAD is an error. Status reads submodules regardless of their ignore
// setting, but cannot see assume-unchanged or skip-worktree entries.
func sourceCommit(ctx context.Context, root string) (string, *bool, error) {
	head, e := gitStdout(ctx, root, "rev-parse", "-q", "--verify", "HEAD^{commit}")
	if e != nil {
		if ctx.Err() != nil {
			return "", nil, ctx.Err()
		}
		unborn, unbornErr := unbornHead(ctx, root)
		if unbornErr != nil || !unborn {
			return "", nil, errors.Join(fmt.Errorf("read git HEAD: %w", gitError(e)), unbornErr)
		}
		return "", nil, nil
	}
	status, e := gitStdout(ctx, root, "--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=normal", "--ignore-submodules=none", "--", ".")
	if e != nil {
		return "", nil, fmt.Errorf("read git status: %w", gitError(e))
	}
	dirty := len(status) > 0
	return strings.TrimSpace(string(head)), &dirty, nil
}

// unbornHead reports whether HEAD names a branch that has no commit yet.
func unbornHead(ctx context.Context, root string) (bool, error) {
	ref, e := gitStdout(ctx, root, "symbolic-ref", "-q", "HEAD")
	if e != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil // detached HEAD: a resolution failure is not unborn.
	}
	_, e = gitStdout(ctx, root, "rev-parse", "-q", "--verify", strings.TrimSpace(string(ref)))
	if e == nil {
		return false, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](e); ok && exitErr.ExitCode() == 1 {
		return true, nil
	}
	return false, fmt.Errorf("verify git HEAD ref: %w", gitError(e))
}

// fingerprintInputs hashes the root's Git inputs and counts them. An empty
// digest means the root is not inside a Git working tree.
func fingerprintInputs(ctx context.Context, root string) (string, int, error) {
	probe, e := gitOutput(ctx, root, "rev-parse", "--is-inside-work-tree")
	if e != nil {
		if ctx.Err() != nil {
			return "", 0, ctx.Err()
		}
		if strings.Contains(string(probe), "not a git repository") {
			return "", 0, nil
		}
		return "", 0, fmt.Errorf("probe git inputs: %w: %s", e, probe)
	}
	if strings.TrimSpace(string(probe)) != "true" {
		return "", 0, errors.New("CI requires a Git working tree, not a bare repository")
	}
	b, e := gitOutput(ctx, root, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if e != nil {
		return "", 0, fmt.Errorf("list git inputs: %w", e)
	}
	index, e := gitIndexEntries(ctx, root)
	if e != nil {
		return "", 0, e
	}
	h := sha256.New()
	inputs := 0
	for name := range strings.SplitSeq(string(b), "\x00") {
		if name == "" {
			continue
		}
		if e := ctx.Err(); e != nil {
			return "", 0, e
		}
		inputs++
		_, _ = fmt.Fprintf(h, "%d:%s\x00", len(name), name)
		entry, tracked := index[name]
		if tracked {
			_, _ = fmt.Fprintf(h, "index:%s:%s\x00", entry.mode, entry.object)
		}
		if tracked && entry.mode == "160000" {
			if e := fingerprintGitlink(ctx, root, name, entry.object, h); e != nil {
				return "", 0, e
			}
			continue
		}
		path := filepath.Join(root, filepath.FromSlash(name))
		info, e := os.Lstat(path)
		if os.IsNotExist(e) {
			_, _ = io.WriteString(h, "missing\x00")
			continue
		}
		if e != nil {
			return "", 0, e
		}
		_, _ = fmt.Fprintf(h, "%s\x00", info.Mode().String())
		if info.Mode()&os.ModeSymlink != 0 {
			target, e := os.Readlink(path)
			if e != nil {
				return "", 0, e
			}
			_, _ = fmt.Fprintf(h, "link:%d:%s\x00", len(target), target)
			continue
		}
		if !info.Mode().IsRegular() {
			return "", 0, fmt.Errorf("unsupported git input type %s", name)
		}
		file, e := os.Open(path)
		if e != nil {
			return "", 0, e
		}
		_, _ = fmt.Fprintf(h, "data:%d:\x00", info.Size())
		_, readErr := io.CopyBuffer(h, &contextReader{ctx: ctx, reader: file}, make([]byte, 64*1024))
		closeErr := file.Close()
		if e := errors.Join(readErr, closeErr); e != nil {
			return "", 0, e
		}

	}
	return hex.EncodeToString(h.Sum(nil)), inputs, nil
}

type gitIndexEntry struct {
	mode, object string
}

// gitIndexEntries returns stage-zero index entries. An unmerged entry has no
// single revision to attest, so CI refuses to run until it is resolved.
func gitIndexEntries(ctx context.Context, root string) (map[string]gitIndexEntry, error) {
	b, err := gitOutput(ctx, root, "ls-files", "--cached", "--stage", "-z")
	if err != nil {
		return nil, fmt.Errorf("list git index inputs: %w", err)
	}
	entries := make(map[string]gitIndexEntry)
	for record := range strings.SplitSeq(string(b), "\x00") {
		if record == "" {
			continue
		}
		header, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("parse git index input %q", record)
		}
		if fields[2] != "0" {
			return nil, fmt.Errorf("cannot attest unmerged git input %s", name)
		}
		if _, exists := entries[name]; exists {
			return nil, fmt.Errorf("duplicate git index input %s", name)
		}
		entries[name] = gitIndexEntry{mode: fields[0], object: fields[1]}
	}
	return entries, nil
}

// fingerprintGitlink records the superproject's indexed submodule revision.
// If the submodule is initialized, it also recursively attests its checked-out
// HEAD and working tree. A non-empty non-repository directory is ambiguous and
// therefore fails closed rather than being silently omitted from CI inputs.
func fingerprintGitlink(ctx context.Context, root, name, object string, h io.Writer) error {
	path := filepath.Join(root, filepath.FromSlash(name))
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		_, _ = fmt.Fprintf(h, "gitlink:%s:uninitialized\x00", object)
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("gitlink %s is not a directory", name)
	}
	top, probeErr := gitOutput(ctx, path, "rev-parse", "--show-toplevel")
	initialized := false
	if probeErr == nil {
		resolvedPath, pathErr := filepath.EvalSymlinks(path)
		resolvedTop, topErr := filepath.EvalSymlinks(strings.TrimSpace(string(top)))
		initialized = pathErr == nil && topErr == nil && resolvedPath == resolvedTop
	}
	if !initialized {
		contents, readErr := os.ReadDir(path)
		if readErr != nil {
			return readErr
		}
		if len(contents) == 0 {
			_, _ = fmt.Fprintf(h, "gitlink:%s:uninitialized\x00", object)
			return nil
		}
		if probeErr != nil {
			return fmt.Errorf("inspect gitlink %s: %w", name, probeErr)
		}
		return fmt.Errorf("gitlink %s is not an initialized Git working tree", name)
	}
	head, err := gitOutput(ctx, path, "rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("read gitlink %s HEAD: %w", name, err)
	}
	// An initialized submodule with no files is still attested by its HEAD.
	nested, _, err := fingerprintInputs(ctx, path)
	if err != nil {
		return fmt.Errorf("fingerprint gitlink %s: %w", name, err)
	}
	if nested == "" {
		return fmt.Errorf("gitlink %s has no Git attestation", name)
	}
	_, _ = fmt.Fprintf(h, "gitlink:%s:head:%s:worktree:%s\x00", object, strings.TrimSpace(string(head)), nested)
	return nil
}

// Git sees the owning working tree, not an index/worktree override inherited from a caller.
func gitCommand(ctx context.Context, root string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	cmd.WaitDelay = time.Second
	for _, e := range os.Environ() {
		key, _, _ := strings.Cut(e, "=")
		if key != "GIT_DIR" && key != "GIT_WORK_TREE" && key != "GIT_INDEX_FILE" && key != "LC_ALL" {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "LC_ALL=C")
	return cmd
}

func gitOutput(ctx context.Context, root string, args ...string) ([]byte, error) {
	return gitCommand(ctx, root, args...).CombinedOutput()
}

// gitStdout keeps stderr out of the result, so a warning is never read as data.
func gitStdout(ctx context.Context, root string, args ...string) ([]byte, error) {
	return gitCommand(ctx, root, args...).Output()
}

// gitError attaches the stderr that gitStdout captured to its exit error.
func gitError(err error) error {
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && len(bytes.TrimSpace(exitErr.Stderr)) > 0 {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(exitErr.Stderr))
	}
	return err
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
