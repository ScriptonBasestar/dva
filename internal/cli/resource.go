package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
	"github.com/spf13/cobra"
)

type resourceChildExit struct {
	code  int
	cause error
}

func (e *resourceChildExit) Error() string { return fmt.Sprintf("child exited %d", e.code) }
func (e *resourceChildExit) Unwrap() error { return e.cause }

type resourceReport struct {
	Schema            string  `json:"schema"`
	PolicyFingerprint string  `json:"policy_fingerprint"`
	Class             string  `json:"class"`
	Priority          string  `json:"priority"`
	WaitDuration      *string `json:"wait_duration"`
	ExecutionDuration *string `json:"execution_duration"`
	Outcome           string  `json:"outcome"`
	ExitCode          *int    `json:"exit_code"`
	ClaimID           string  `json:"claim_id,omitempty"`
	// ExternalDeadline records DVA_DEADLINE when the caller set it; Binding says
	// it, not --execution-timeout or --wait-timeout, ended the run.
	ExternalDeadline *resourceExternalDeadline `json:"external_deadline,omitempty"`
}

// resourceExternalDeadline is the DVA_DEADLINE record of a resource run.
type resourceExternalDeadline struct {
	Value     string `json:"value"`
	Canonical string `json:"canonical"`
	Source    string `json:"source"`
	Budget    string `json:"budget_seconds,omitempty"`
	Binding   bool   `json:"binding"`
}

var resourceStateDirectory = resourceadmission.DefaultDirectory
var resourceReportSync = func(f *os.File) error { return f.Sync() }
var resourceReportClose = func(f *os.File) error { return f.Close() }

// resourceExecutionContext bounds the child by --execution-timeout. Tests
// replace it to decide when the limit expires instead of racing a wall clock
// against child startup.
var resourceExecutionContext = context.WithTimeout

func newResourceCommand() *cobra.Command {
	var policyPath, class, priority, waitLimit, executionLimit, reportPath string
	var queueShare bool
	var cpu int
	resource := &cobra.Command{Use: "resource", Short: "Coordinate cooperative host resources", Long: "Coordinate classified local workloads using the host resource policy.", SilenceUsage: true, SilenceErrors: true}
	run := &cobra.Command{Use: "run -- COMMAND [ARG...]", Short: "Run a classified command", Long: "Wait for a cooperative host resource lease and run the command. An interrupted active lease remains quarantined for operator review.", Args: cobra.MinimumNArgs(1), RunE: func(cmd *cobra.Command, args []string) (resultErr error) {
		if os.Getenv("DVA_RESOURCE_SUPERVISED") != "" || os.Getenv("DVA_CI_PARENT_RUN") != "" {
			return errors.New("nested resource admission is unsupported")
		}
		resolvedPolicy, err := resolveResourcePolicyPath(policyPath)
		if err != nil {
			return err
		}
		policyPath = resolvedPolicy
		p, digest, err := resourceadmission.ReadPolicy(policyPath)
		if err != nil {
			return err
		}
		if class != "heavy" && class != "light" {
			return errors.New("resource class must be heavy or light")
		}
		if priority != "interactive" && priority != "normal" && priority != "background" {
			return errors.New("invalid resource priority")
		}
		wait, err := time.ParseDuration(waitLimit)
		if err != nil || wait <= 0 {
			return errors.New("wait timeout must be positive")
		}
		execution, err := time.ParseDuration(executionLimit)
		if err != nil || execution <= 0 {
			return errors.New("execution timeout must be positive")
		}
		share, err := resourceRunShare(cmd, p, class, queueShare, cpu)
		if err != nil {
			return err
		}
		// DVA_DEADLINE refuses before admission when invalid or expired, and
		// otherwise shortens both the admission wait and the execution timeout.
		ext, err := deadline.Start(time.Now())
		if err != nil {
			return err
		}
		dir, err := resourceStateDirectory()
		if err != nil {
			return err
		}
		var report *os.File
		if reportPath != "" {
			report, err = resourceadmission.CreateReport(reportPath)
			if err != nil {
				return err
			}
			defer func() {
				if closeErr := resourceReportClose(report); closeErr != nil {
					_, printErr := fmt.Fprintf(cmd.ErrOrStderr(), "resource report close failed: %v\n", closeErr)
					resultErr = errors.Join(resultErr, printErr)
				}
			}()
		}
		result := resourceReport{Schema: "dva-resource-run/1", PolicyFingerprint: digest, Class: class, Priority: priority, Outcome: "waiting"}
		if ext != nil {
			result.ExternalDeadline = &resourceExternalDeadline{Value: ext.Value, Canonical: ext.Canonical(), Source: ext.SourceName(), Budget: ext.Budget}
		}
		writeReport := func() error {
			if report == nil {
				return nil
			}
			if err := json.NewEncoder(report).Encode(result); err != nil {
				return err
			}
			return resourceReportSync(report)
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		ctx, cancelExternal := ext.Bound(ctx)
		defer cancelExternal()
		waitCtx, cancel := context.WithTimeout(ctx, wait)
		started := time.Now()
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "resource waiting class=%s priority=%s\n", class, priority)
		waitDone := make(chan struct{})
		go func() {
			defer close(waitDone)
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-waitCtx.Done():
					return
				case <-ticker.C:
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "resource waiting class=%s elapsed=%s\n", class, time.Since(started).Round(time.Second))
				}
			}
		}()
		cwd, _ := os.Getwd()
		share.Origin = cirun.ResourceOrigin(cwd, "", "resource-run")
		lease, err := resourceadmission.AcquireShare(waitCtx, dir, p, digest, class, priority, share)
		cancel()
		<-waitDone
		waitDuration := time.Since(started).String()
		result.WaitDuration = &waitDuration
		if err != nil && deadline.Binding(ctx, nil) {
			result.ExternalDeadline.Binding = true
			err = errors.Join(err, context.Cause(ctx))
		}
		if err != nil {
			result.Outcome = "admission_failed"
			return errors.Join(err, writeReport())
		}
		result.ClaimID = lease.ID()
		execCtx, execCancel := resourceExecutionContext(ctx, execution)
		defer execCancel()
		child := exec.Command(args[0], args[1:]...)
		child.WaitDelay = time.Second
		for _, value := range os.Environ() {
			if !strings.HasPrefix(value, "DVA_RESOURCE_SUPERVISED=") {
				child.Env = append(child.Env, value)
			}
		}
		workerLimit := p.WorkerLimit(class, priority, share.Cores)
		child.Env = resourceadmission.CapWorkerEnvironment(append(child.Env, "DVA_RESOURCE_SUPERVISED=1"), workerLimit)
		resourceConfigureProcess(child)
		child.Stdin = cmd.InOrStdin()
		child.Stdout = cmd.OutOrStdout()
		child.Stderr = cmd.ErrOrStderr()
		started = time.Now()
		childWaited := false
		// Announce the launch on the claim before Start: a supervisor crash
		// before the group is recorded then leaves the claim unprovable
		// (operator recovery) instead of looking ended.
		trackCtx, cancelTrack := context.WithTimeout(context.Background(), time.Second)
		err = lease.BeginLaunch(trackCtx)
		cancelTrack()
		if err == nil {
			err = child.Start()
			trackCtx, cancelTrack = context.WithTimeout(context.Background(), time.Second)
			if err != nil {
				err = errors.Join(err, lease.EndLaunch(trackCtx))
			} else if trackErr := lease.TrackProcessGroup(trackCtx, child.Process.Pid); trackErr != nil {
				// The launch stays announced, so the claim is never auto-released.
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "resource lease process group record failed; a crash would need operator recovery: %v\n", trackErr)
			}
			cancelTrack()
		}
		if err == nil {
			waited := make(chan error, 1)
			go func() { waited <- child.Wait() }()
			select {
			case err = <-waited:
				childWaited = true
			case <-execCtx.Done():
				select {
				case err = <-waited:
					childWaited = true
				default:
					termErr := resourceTermGroup(child.Process.Pid)
					select {
					case err = <-waited:
						childWaited = true
					case <-time.After(750 * time.Millisecond):
						killErr := resourceKillGroup(child.Process.Pid)
						select {
						case err = <-waited:
							childWaited = true
						case <-time.After(2 * time.Second):
							err = errors.New("child wait did not complete; lease retained")
						}
						err = errors.Join(err, killErr)
					}
					if childWaited && !resourceGroupGone(child.Process.Pid) {
						time.Sleep(750 * time.Millisecond)
					}
					if !resourceGroupGone(child.Process.Pid) {
						killErr := resourceKillGroup(child.Process.Pid)
						if killErr != nil {
							_, printErr := fmt.Fprintf(cmd.ErrOrStderr(), "resource group kill failed: %v\n", killErr)
							err = errors.Join(err, printErr)
						}
						err = errors.Join(err, killErr)
					}
					if termErr != nil {
						_, printErr := fmt.Fprintf(cmd.ErrOrStderr(), "resource group terminate failed: %v\n", termErr)
						err = errors.Join(err, printErr)
					}
					err = errors.Join(err, termErr)
				}
			}
		}
		if child.Process != nil {
			executionDuration := time.Since(started).String()
			result.ExecutionDuration = &executionDuration
		}
		code := 0
		var exitErr *exec.ExitError
		if err != nil && errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			code = 124
			result.Outcome = "timed_out"
			if deadline.Binding(execCtx, nil) {
				result.ExternalDeadline.Binding = true
				_, _ = fmt.Fprintln(cmd.ErrOrStderr(), context.Cause(execCtx))
			}
		} else if errors.As(err, &exitErr) {
			code = resourceSignalExit(exitErr)
			result.Outcome = "child_failed"
		} else if err != nil {
			result.Outcome = "start_failed"
		} else {
			result.Outcome = "succeeded"
		}
		if child.Process != nil && (err == nil || exitErr != nil || code == 124) {
			result.ExitCode = &code
		}
		if childWaited {
			lease.ObserveWait(child.ProcessState, time.Since(started))
		}
		if child.Process == nil || (childWaited && resourceGroupGone(child.Process.Pid)) {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), time.Second)
			releaseErr := lease.Complete(cleanupCtx)
			cleanupCancel()
			if releaseErr != nil {
				err = errors.Join(err, releaseErr)
				_, printErr := fmt.Fprintf(cmd.ErrOrStderr(), "resource lease release failed: %v\n", releaseErr)
				err = errors.Join(err, printErr)
			}
		} else {
			result.Outcome = "quarantined"
			if quarantineErr := lease.Quarantine(); quarantineErr != nil {
				err = errors.Join(err, quarantineErr)
			}
			quarantineErr := fmt.Errorf("resource lease %s quarantined: child process group may remain; operator review required", lease.ID())
			err = errors.Join(err, quarantineErr)
			_, printErr := fmt.Fprintln(cmd.ErrOrStderr(), quarantineErr)
			err = errors.Join(err, printErr)
		}
		if reportErr := writeReport(); reportErr != nil {
			_, printErr := fmt.Fprintf(cmd.ErrOrStderr(), "resource report failed: %v\n", reportErr)
			err = errors.Join(err, printErr)
		}
		if code != 0 {
			return &resourceChildExit{code: code, cause: err}
		}
		return err
	}}
	run.Flags().StringVar(&policyPath, "policy", "", "Absolute host policy path (or DVA_RESOURCE_POLICY)")
	run.Flags().StringVar(&class, "class", "", "Resource class: heavy or light")
	run.Flags().StringVar(&priority, "priority", "normal", "Priority: interactive, normal or background")
	run.Flags().StringVar(&waitLimit, "wait-timeout", "5m", "Maximum admission wait")
	run.Flags().StringVar(&executionLimit, "execution-timeout", "", "Maximum child execution time")
	run.Flags().StringVar(&reportPath, "report-file", "", "New private report path")
	run.Flags().BoolVar(&queueShare, "queue-share", false, "Take the lease in the queue's CPU share, as the host's scheduled runner does; a job larger than the share exits 2 (exceeds_queue_share) before admission")
	run.Flags().IntVar(&cpu, "cpu", 0, "With --queue-share, the cores the command declares (default: light 1, heavy the whole queue core share)")
	var history, observations bool
	var statusPolicy string
	status := &cobra.Command{Use: "status", Short: "Inspect cooperative resource claims", Long: "Read current waiting and running claims. Interrupted active claims remain quarantined for operator review.", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		statusPolicy, err := resolveResourcePolicyPath(statusPolicy)
		if err != nil {
			return err
		}
		p, digest, err := resourceadmission.ReadPolicy(statusPolicy)
		if err != nil {
			return err
		}
		dir, err := resourceStateDirectory()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(cmd.Context(), time.Second)
		defer cancel()
		if observations {
			rows, err := resourceadmission.Observations(ctx, dir, time.Now())
			if err != nil {
				return err
			}
			return writeResult(cmd, rows)
		}
		if history {
			rows, err := resourceadmission.History(ctx, dir)
			if err != nil {
				return err
			}
			return writeResult(cmd, rows)
		}
		entries, err := resourceadmission.StatusForPolicy(ctx, dir, p, digest)
		if err != nil {
			return err
		}
		return writeResult(cmd, entries)
	}}
	status.Flags().BoolVar(&history, "history", false, "Show the most recent 128 completed resource leases")
	status.Flags().BoolVar(&observations, "observations", false, "Show hourly CPU usage, drain idle samples and light decisions")
	status.MarkFlagsMutuallyExclusive("history", "observations")
	status.Flags().StringVar(&statusPolicy, "policy", "", "Absolute host policy path (or DVA_RESOURCE_POLICY)")
	registerCommands(resource, outputStream, run)
	registerCommands(resource, outputJSONDoc, status, newResourceRecoverCommand())
	resource.GroupID = "core"
	return resource
}

// resourceRunShare validates --queue-share and --cpu after the class is known
// and returns the lease's share. --cpu means nothing without --queue-share,
// because a person's run is held to no share. A queue job larger than a share
// would never be admitted, so it is refused here, before DVA_DEADLINE, the
// report file or the wait: exit 2 with exceeds_queue_share and which limit.
func resourceRunShare(cmd *cobra.Command, p resourceadmission.Policy, class string, queueShare bool, cpu int) (resourceadmission.Share, error) {
	if cmd.Flags().Changed("cpu") {
		if !queueShare {
			return resourceadmission.Share{}, errors.New("--cpu applies only with --queue-share")
		}
		if cpu < 1 {
			return resourceadmission.Share{}, errors.New("--cpu must be a positive integer")
		}
	}
	if !queueShare {
		return resourceadmission.Share{}, nil
	}
	cores := resourceadmission.QueueCores(class, cpu)
	if err := resourceadmission.CheckQueueShare(p, class, cores); err != nil {
		if _, ok := errors.AsType[*resourceadmission.QueueShareError](err); ok {
			// resourceChildExit exits silently with its code, so the reason
			// is printed here in Execute's failure shape: the --json
			// envelope (with this exit code; the message names the reason
			// and the limit) and the stderr ERROR line.
			emitFailureJSONWithExit(err, resourceShareExitCode)
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "\nERROR: %v\n", err)
			return resourceadmission.Share{}, &resourceChildExit{code: resourceShareExitCode, cause: err}
		}
		return resourceadmission.Share{}, err
	}
	return resourceadmission.Share{Pool: resourceadmission.QueuePool, Cores: cores}, nil
}

// resourceShareExitCode is the exit of a queue job larger than the queue share
// (dva TASK-638 «몫보다 큰 작업»).
const resourceShareExitCode = 2

func init() { registerCommands(rootCmd, outputGroup, newResourceCommand()) }
