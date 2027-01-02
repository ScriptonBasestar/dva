package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	dvaexec "github.com/ScriptonBasestar/dva/internal/exec"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/ScriptonBasestar/dva/internal/outrelay"
)

var ciProject, ciSubproject string
var ciFresh bool
var ciLookup bool
var ciPlan bool
var ciList bool
var ciStep, ciTarget string
var ciStaticOnly bool
var ciReport string
var (
	ciQueue    bool
	ciWait     time.Duration
	ciSchedule string
)
var runCI = cirun.Run
var runQueuedCI = cirun.RunQueued

func requireLocalQueueOwner() error {
	if cirun.QueueOwner() != "dva" {
		return errors.New("this step is managed by Pipechain (PIPECHAIN_BUILD_ID): run dva ci <profile> directly without the local queue")
	}
	return nil
}

// The supervisor runs this same DVA binary, which honours DVA_DEADLINE itself, so the hand-off
// replaces the process even under DVA_DEADLINE (after refusing an invalid or expired value).
var replaceCIProcess = dvaexec.ReplaceProcessArgv

const ciSupervisorEnv = "DVA_CI_SUPERVISOR"

func ciHelpLong() string {
	var b strings.Builder
	b.WriteString("Without a profile, show help.\n\nUse --list --json to inspect available entrypoints, optional profiles, and reusable checks without running commands.\n--list defaults to JSON and supports compact agent output.\n\nChoose a check by scope (quick, static, affected, full). See scope_profiles in --list.\nGit events (commit, push, merge) describe when a hook needs evidence. A hook may reuse an existing result.\nCompatibility aliases resolve explicit CLI calls only. They do not install or trigger hooks.\n\nWhen ci.contract is standard, these four entrypoints are required:\n")
	allIndependent := true
	for _, entrypoint := range config.StandardCIEntrypoints() {
		fmt.Fprintf(&b, "  %s — %s. %s", entrypoint.Name, entrypoint.Purpose, entrypoint.Description)
		if len(entrypoint.AutomaticallyIncludes) > 0 {
			allIndependent = false
			fmt.Fprintf(&b, " Automatically includes: %s.", strings.Join(entrypoint.AutomaticallyIncludes, ", "))
		}
		b.WriteByte('\n')
	}
	if allIndependent {
		b.WriteString("These entrypoints do not automatically include one another; full covers its declared scope only.\n")
	}
	b.WriteString("Reusable command bodies belong in ci.checks and are selected with uses. Optional named groups belong in ci.profiles; standard entrypoints do not automatically run them. Legacy configurations without ci.contract: standard may continue using optional profiles.\n")
	b.WriteString("\nName checks by scope: quick (staged integrity), static (analysis), affected (impacted tests), full (complete gate). Inspect --list for availability. On a hosted PR route run quick once before commit, then publish without another local check. Use dva ci history to inspect receipts. Each profile needs a finite effective timeout from its declaration or budget defaults. Commit defaults to a 10s warning and a 30s timeout. ")
	b.WriteString("For legacy callers only, push selects dev unless ci.profiles.push is declared. The merge budget limits publication only. Use --plan to read declarations without loading the project environment, --dry-run to inspect the resolved execution plan, or --lookup to inspect result reuse eligibility. ")
	b.WriteString("Managed native profiles share device admission and wait for matching checks. Other lock conflicts return busy. ")
	b.WriteString("--project runs a declared subproject's own profile in its directory. --subproject uses the root profile and exports DVA_CI_SUBPROJECT.")
	return b.String()
}

var ciCmd = &cobra.Command{
	Use:   "ci [profile]",
	Short: "List CI entrypoints or run an explicit profile",
	Long:  ciHelpLong(),
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		supervised := cmd.Flags().Changed("supervised-admission-v2")
		if supervised {
			enabled, _ := cmd.Flags().GetBool("supervised-admission-v2")
			if !enabled || cmd.Name() != "ci" || len(args) != 1 || args[0] != "push" {
				return errors.New("--supervised-admission-v2 requires ci push")
			}
			for _, flags := range []*pflag.FlagSet{cmd.Flags(), cmd.InheritedFlags()} {
				flags.Visit(func(f *pflag.Flag) {
					if f.Name != "json" && f.Name != "supervised-admission-v2" {
						enabled = false
					}
				})
			}
			if !enabled || ciQueue || ciList || ciPlan || ciLookup || ciStaticOnly || dryRun {
				return errors.New("--supervised-admission-v2 accepts only --json")
			}
			if _, configured := os.LookupEnv(ciSupervisorEnv); configured {
				return errors.New("--supervised-admission-v2 requires a direct supervisor child")
			}
		}
		if err := checkCIReportFlags(cmd); err != nil {
			return err
		}
		if cmd.Flags().Changed("budget") {
			return printEventBudget(cmd, args)
		}
		if ciList {
			if len(args) != 0 {
				return errors.New("--list cannot be combined with a profile name")
			}
			for _, name := range []string{"lookup", "plan", "step", "target", "static-only", "fresh", "queue", "staged", "wait", "schedule", "queue-purpose", "queue-series", "policy", "priority", "no-debounce", "executor", "head", "base", "rerun", "project", "subproject", "dry-run", "debug", "max-rows"} {
				if cmd.Flags().Changed(name) || cmd.InheritedFlags().Changed(name) {
					return fmt.Errorf("--list cannot be combined with --%s", name)
				}
			}
			c, err := loadConfig(config.ForCI())
			if err != nil {
				return err
			}
			return printCIList(c)
		}
		if ciTarget != "" && ciStep == "" {
			return errors.New("--target requires --step")
		}
		if (cmd.Flags().Changed("step") && ciStep == "") || (cmd.Flags().Changed("target") && ciTarget == "") {
			return errors.New("--step and --target cannot be empty")
		}
		if ciStep != "" && (ciQueue || ciStaticOnly || ciProject != "" || ciSubproject != "") {
			return errors.New("--step cannot be combined with queue, static-only, project, or subproject")
		}
		autoReuseFile := os.Getenv("DVA_CI_PIPECHAIN_REUSE_FILE")
		if len(args) == 0 && !ciPlan && !ciLookup && !dryRun && !ciStaticOnly {
			if cmd.Flags().NFlag() > 0 || ciQueue || ciFresh {
				return errors.New("CI execution requires an explicit profile, e.g. dva ci dev")
			}
			return cmd.Help()
		}
		if len(args) > 0 && strings.TrimSpace(args[0]) == "" {
			return errors.New("CI profile must not be blank")
		}
		if ciPlan || ciStaticOnly {
			for _, name := range []string{"plan", "static-only", "json"} {
				count := 0
				for _, arg := range os.Args[1:] {
					if arg == "--" {
						break
					}
					if arg == "--"+name || strings.HasPrefix(arg, "--"+name+"=") {
						count++
					}
				}
				if count > 1 {
					return fmt.Errorf("--%s may only be specified once", name)
				}
			}
		}
		if cmd.Flags().Changed("static-only") && !ciStaticOnly {
			return errors.New("--static-only=false is not supported")
		}
		if cmd.Flags().Changed("plan") && !ciPlan {
			return errors.New("--plan=false is not supported")
		}
		if ciPlan && (ciLookup || dryRun || ciFresh || ciProject != "" || ciSubproject != "") {
			return errors.New("--plan cannot be combined with CI execution or preview options")
		}
		if ciPlan {
			for _, name := range []string{"lookup", "fresh", "project", "subproject", "dry-run", "debug", "queue", "wait", "schedule"} {
				if cmd.Flags().Changed(name) || cmd.InheritedFlags().Changed(name) {
					return fmt.Errorf("--plan cannot be combined with --%s", name)
				}
			}
		}
		if ciLookup && dryRun {
			return errors.New("--lookup and --dry-run are separate read-only operations")
		}
		if (ciQueue || cmd.Flags().Changed("wait") || cmd.Flags().Changed("schedule")) && (ciLookup || dryRun) {
			return errors.New("--queue applies to CI execution, not to --lookup or --dry-run")
		}
		if err := checkQueueFlags(cmd); err != nil {
			return err
		}
		if ciQueue {
			if err := requireLocalQueueOwner(); err != nil {
				return err
			}
		}
		if ciStaticOnly && (ciLookup || dryRun || ciFresh || ciProject != "" || ciSubproject != "") {
			return errors.New("--static-only cannot be combined with CI execution or preview options")
		}
		if ciStaticOnly {
			for _, name := range []string{"lookup", "fresh", "project", "subproject", "dry-run", "debug", "queue", "wait", "schedule"} {
				if cmd.Flags().Changed(name) || cmd.InheritedFlags().Changed(name) {
					return fmt.Errorf("--static-only cannot be combined with --%s", name)
				}
			}
		}
		// The asynchronous intake starts no step, so it is never handed to the
		// supervisor and spends no budget. `dva ci queue drain` is a subcommand
		// whose RunE never reaches this branch, and it refuses DVA_CI_SUPERVISOR
		// itself: the drain sets its own bounds per request (dva TASK-639).
		intake := ciQueue && !cmd.Flags().Changed("wait")
		if supervisor, configured := os.LookupEnv(ciSupervisorEnv); configured && !dryRun && !ciLookup && !ciPlan && !intake {
			if !filepath.IsAbs(supervisor) {
				return fmt.Errorf("%s requires an absolute executable path", ciSupervisorEnv)
			}
			self, err := os.Executable()
			if err != nil {
				return err
			}
			// The supervisor owns this process tree. Its DVA child must not
			// delegate the same invocation back to the supervisor.
			var environ []string
			for _, item := range os.Environ() {
				if !strings.HasPrefix(item, ciSupervisorEnv+"=") {
					environ = append(environ, item)
				}
			}
			return replaceCIProcess(append([]string{supervisor, self}, os.Args[1:]...), environ)
		}
		repair := cirun.PrepareRepairReporter()
		if repair != nil {
			defer func() { _ = repair.Close() }()
		}
		waitReporter := cirun.PrepareWaitReporter()
		defer waitReporter.Close()
		if supervised {
			if err := waitReporter.RequireAdmission(); err != nil {
				return err
			}
		}
		if intake {
			return runQueueIntake(cmd, args)
		}
		if ciStaticOnly {
			if len(args) > 0 && args[0] != "commit" {
				return errors.New("--static-only supports only the commit profile")
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
			defer stop()
			return runCIStatic(ctx, ciPlan)
		}
		c, err := loadConfig(config.ForCI())
		if err != nil {
			return err
		}
		if err := ciSubprojectDeclared(c, ciProject, ciSubproject); err != nil {
			return err
		}
		root := c
		c, err = ciOwner(c, ciProject)
		if err != nil {
			return err
		}
		name := config.DefaultCIProfileName
		if len(args) != 0 {
			name = args[0]
		}
		name = c.CIProfileName(name)
		var profile config.CIProfile
		if ciStep != "" {
			profile, err = c.ResolveCIProfileForSelection(name)
		} else {
			profile, err = c.ResolveCIProfile(name)
		}
		if err != nil {
			return err
		}
		profile, selection, runName, err := selectCIProfile(name, profile, ciStep, ciTarget)
		if err != nil {
			return err
		}
		// Async intake returned above. --queue --wait still runs the working copy.
		if profile.QueueOnly && !ciPlan && !dryRun && !ciLookup {
			return fmt.Errorf("ci profile %q sets queue_only: use an asynchronous --queue request without --wait", name)
		}
		if ciQueue && profile.QueueBaseRequired {
			return fmt.Errorf("ci profile %q requires an asynchronous --queue request with --base", name)
		}
		if ciPlan {
			return printCIPlanWithInputs(name, profile, c.CI.Contract, cirun.InspectQueueInputs(cmd.Context(), c.FileDir()), selection)
		}
		owned := newOwnedConfigEnvironment(c)
		if err := envIncompleteError(owned.report); err != nil {
			return err
		}
		// The preview prints the Options Run would receive, so the dry-run test
		// also covers the flag-to-Options wiring.
		scope := "full"
		if ciStep != "" || selection != nil {
			scope = "partial"
		}
		opts := cirun.Options{ConfigPath: filepath.Base(c.FilePath()), Root: c.FileDir(), ProfileName: runName, Subproject: ciSubproject, Profile: profile, Env: owned.env.EnvSlice(), Fresh: ciFresh || profile.Fresh, Contract: c.CI.Contract, Entrypoint: name, Scope: scope}
		if supervised && !supportsSupervisedAdmission(opts) {
			return errors.New("--supervised-admission-v2 requires managed direct push")
		}
		if selection != nil {
			filtered := opts.Env[:0]
			for _, entry := range opts.Env {
				if !strings.HasPrefix(entry, "DVA_CI_TARGET=") {
					filtered = append(filtered, entry)
				}
			}
			opts.Env = append(filtered, "DVA_CI_TARGET="+selection.Target)
		}
		opts.WorkerEnvironment = map[string]bool{}
		for _, key := range []string{"CARGO_BUILD_JOBS", "RUST_TEST_THREADS"} {
			_, opts.WorkerEnvironment[key] = owned.env.Vars[key]
		}
		if dryRun {
			profile.Fresh = opts.Fresh
			workers, err := cirun.PreviewWorkers(opts)
			if err != nil {
				return err
			}
			external, err := ciExternalDeadlinePreview(&profile, time.Now())
			if err != nil {
				return err
			}
			return output.PrintJSON(struct {
				config.CIProfile
				Subproject       string              `json:"subproject,omitempty"`
				Workers          []cirun.StepWorkers `json:"workers"`
				ExternalDeadline *ciDeadlinePreview  `json:"external_deadline,omitempty"`
				Selection        *ciSelection        `json:"selection,omitempty"`
			}{profile, opts.Subproject, workers, external, selection})
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		if ciLookup {
			report, err := cirun.Lookup(ctx, opts)
			if err != nil {
				return err
			}
			return output.PrintJSON(struct {
				cirun.LookupReport
				Selection *ciSelection `json:"selection,omitempty"`
			}{report, selection})
		}
		var reporter *ciReporter
		if cmd.Flags().Changed("report") {
			counts := trackerRunProfile(cirun.Report{Profile: runName, Entrypoint: name})
			reporter = newCIReporter(ciReport, c, root, ciSubproject, counts, opts.Env)
		}
		if os.Getenv(cirun.FederationEnv) == "" && standardContractAllowsAutomaticReuse(c.CI.Contract, pipechainLookupEligible(selection, autoReuseFile, opts.Fresh, ciQueue, ciProject, ciSubproject, os.Getenv("PIPECHAIN_BUILD_ID"))) {
			reused, err := automaticPipechainReuse(ctx, cmd, autoReuseFile, c.FileDir(), name, profile)
			if err != nil {
				return err
			}
			if reused {
				return nil
			}
		}
		surviveClosedConsole()
		writer := cmd.OutOrStdout()
		if jsonOutput {
			writer = cmd.ErrOrStderr()
		}
		// The run must not wait for the console: a stalled one would hold a step's
		// output copier past its WaitDelay and fail a passing step. The command
		// waits for the console only after the run settled its result and
		// released its locks. Stopping the signal context first lets the next
		// signal end a process whose console never resumes.
		finishConsole := func() error { return nil }
		var logTail agentLog
		if llmOutput {
			writer = &logTail
		} else {
			console := outrelay.New(writer)
			writer = console
			finishConsole = func() error {
				stop()
				if err := console.Finish(); err != nil {
					return fmt.Errorf("write ci console output: %w", err)
				}
				return nil
			}
			defer func() { _ = finishConsole() }() // Early returns already carry an error.
		}
		opts.Output = writer
		var report cirun.Report
		var runErr error
		if os.Getenv(cirun.FederationEnv) != "" || cirun.UseReceiptStore(opts) {
			source, err := ciKeySource(c, owned.report)
			if err != nil {
				return err
			}
			opts.WaitReporter = waitReporter
			var req *cirun.QueueRequest
			if ciQueue {
				q, err := queueRequest(c, owned.report)
				if err != nil {
					return err
				}
				req = &q
			}
			report, runErr = cirun.RunFederated(ctx, opts, source, req)
			if errors.Is(runErr, cirun.ErrQueueWait) {
				noteReportNotQueued(cmd)
				return queueHandoff(ctx, cmd, name, runErr, finishConsole)
			}
		} else if ciQueue {
			req, err := queueRequest(c, owned.report)
			if err != nil {
				return err
			}
			report, runErr = runQueuedCI(ctx, opts, req)
			if errors.Is(runErr, cirun.ErrQueueWait) {
				// The wait ended before the profile ran: queue the request
				// instead of discarding it (ADR-0013 §5).
				noteReportNotQueued(cmd)
				return queueHandoff(ctx, cmd, name, runErr, finishConsole)
			}
		} else if cirun.ManagedDirect(opts) {
			opts.WaitReporter = waitReporter
			source, sourceErr := ciKeySource(c, owned.report)
			if sourceErr != nil {
				return sourceErr
			}
			report, runErr = cirun.RunDirect(ctx, opts, source)
			if repair != nil && ctx.Err() == nil {
				cirun.ReportCheckFailure(repair, report, runErr)
			}
		} else {
			report, runErr = runCI(ctx, opts)
		}
		// finishConsole ends ctx, so ask now whether a signal ended the run.
		interrupted := ctx.Err() != nil
		runErr = errors.Join(markExternalDeadline(report, runErr), finishConsole())
		if llmOutput && runErr != nil && len(logTail.tail) > 0 {
			if logTail.omitted > 0 {
				_, err := fmt.Fprintf(cmd.ErrOrStderr(), "[%d bytes omitted, see log_path]\n", logTail.omitted)
				runErr = errors.Join(runErr, err)
			}
			_, err := fmt.Fprintln(cmd.ErrOrStderr(), string(logTail.tail))
			runErr = errors.Join(runErr, err)
		}
		if jsonOutput {
			reporter.report(cmd, &report, interrupted)
			if err := output.PrintJSON(report); err != nil {
				return errors.Join(runErr, err)
			}
		} else if report.ID != "" {
			line := fmt.Sprintf("CI %s: %s (%s)", report.ID, report.Status, report.Duration)
			if report.Queue != nil {
				line += fmt.Sprintf(" queue %s after %s key %s", report.Queue.Role, report.Queue.Waited, report.Queue.Key)
			}
			_, printErr := fmt.Fprintln(cmd.OutOrStdout(), line)
			runErr = errors.Join(runErr, printErr)
			// The verdict is on screen before a slow tracker is waited for.
			reporter.report(cmd, &report, interrupted)
		}
		if report.ID != "" && !interrupted && !dryRun {
			exportAfterRun(cmd)
		}
		return runErr
	},
}

// pipechainLookupEligible describes the existing automatic reuse path without
// loading its policy or contacting the server.
func pipechainLookupEligible(selection *ciSelection, policy string, fresh, queued bool, project, subproject, buildID string) bool {
	return selection == nil && policy != "" && !fresh && !queued && project == "" && subproject == "" && buildID == ""
}

// ciSubprojectDeclared accepts only a subproject the root declares, so the name
// a step receives is one the root owns; whatever the step hands it to rejects a
// name it does not declare itself. --project already moves the run into the
// child, where the root's subproject names no longer apply.
func ciSubprojectDeclared(c *config.Config, project, subproject string) error {
	if subproject == "" {
		return nil
	}
	if project != "" {
		return errors.New("--subproject runs the root's profile and cannot be combined with --project")
	}
	if _, ok := c.Subprojects[subproject]; !ok {
		return fmt.Errorf("unknown CI subproject %q", subproject)
	}
	return nil
}

func ciOwner(c *config.Config, project string) (*config.Config, error) {
	if project == "" {
		return c, nil
	}
	sub, ok := c.Subprojects[project]
	if !ok {
		return nil, fmt.Errorf("unknown CI project %q", project)
	}
	children, err := config.LoadSubprojects(c.FileDir(), map[string]config.SubprojectConfig{project: sub}, config.ForCI())
	if err != nil {
		return nil, err
	}
	return children[project], nil
}

func init() {
	ciCmd.GroupID = "core"
	ciCmd.Flags().Bool("supervised-admission-v2", false, "Require a supervisor-confirmed deadline before starting a managed push")
	_ = ciCmd.Flags().MarkHidden("supervised-admission-v2")
	ciCmd.Flags().String("budget", "", "Inspect quick, static, affected, full or legacy dev, commit, push, integrate, release budgets. merge limits publication only")
	ciCmd.Flags().BoolVar(&ciList, "list", false, "List available CI entrypoints, profiles, and reusable checks as JSON (use --json for full details)")
	ciCmd.Flags().BoolVar(&ciLookup, "lookup", false, "Inspect current step reuse eligibility without executing checks or writing CI state")
	ciCmd.Flags().BoolVar(&ciPlan, "plan", false, "Inspect CI declarations without loading the project environment or executing commands")
	ciCmd.Flags().StringVar(&ciStep, "step", "", "Run a declared selectable step and its prerequisites")
	ciCmd.Flags().StringVar(&ciTarget, "target", "", "Target accepted by the selected step's target_pattern")
	ciCmd.Flags().BoolVar(&ciStaticOnly, "static-only", false, "Run the registered host static provider independently of project CI commands")
	ciCmd.Flags().BoolVar(&ciFresh, "fresh", false, "Execute all steps without result reuse; exports DVA_CI_FRESH=1 for project-owned test caches")
	ciCmd.Flags().BoolVar(&ciStaged, "staged", false, "With --queue, pin the staged Git tree locally (required or user)")
	bindQueueIntakeFlags(ciCmd, &ciQueue, &ciHead, &ciBase, &ciQueuePurpose, &ciQueueSeries, &ciQueuePriority, &ciRerun)
	ciCmd.Flags().DurationVar(&ciWait, "wait", 0, "With --queue, the longest time to stay queued, such as 30m; when it ends first the request is queued asynchronously")
	ciCmd.Flags().StringVar(&ciSchedule, "schedule", "", "With --queue --wait, the absolute path of the CI schedule file (default $"+cirun.ScheduleEnv+")")
	ciCmd.Flags().StringVar(&ciQueuePolicy, "policy", "", "Queue policy: latest-pending (default for eligible required and optional checks), latest-only (optional), all (pin exact SHA)")
	ciCmd.Flags().BoolVar(&ciNoDebounce, "no-debounce", false, "Skip the configured quiet period for a new asynchronous request")
	ciCmd.Flags().StringVar(&ciExecutor, "executor", "", "Direct an asynchronous shared queue request to a named worker")
	ciCmd.Flags().StringVar(&ciProject, "project", "", "Run a declared subproject's own CI profile")
	ciCmd.Flags().StringVar(&ciSubproject, "subproject", "", "Run this root's CI profile with a declared subproject's name exported as "+config.CISubprojectEnv)
	addReportFlag(ciCmd, &ciReport)
	var roots []string
	var delta, activeOnly, withTracker bool
	status := &cobra.Command{
		Use: "status", Short: "List CI run receipts on this machine", Args: cobra.NoArgs,
		Long: "List local CI receipts, including active executions. Interrupted runs without a lock are stale. With --delta pass the accumulated versions JSON object on stdin ({} initially). With --with-tracker, each receipt that reported to a tracker is read with the current config at its root, which runs the tracker command declared there. That happens only for the current checkout, its declared subprojects and the --root values; any other root is skipped with a warning.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateCIStatus(roots, activeOnly, delta); err != nil {
				return err
			}
			// Without --with-tracker no config and no secret is read.
			show := func(reports []cirun.Report) {
				if withTracker {
					attachTrackerStatus(cmd, roots, reports)
				}
			}
			if activeOnly {
				reports, err := cirun.ActiveForRoots("", roots)
				if err != nil {
					return err
				}
				show(reports)
				return output.PrintJSON(reports)
			}
			if !delta {
				reports, err := listCIReports(roots)
				if err != nil {
					return err
				}
				show(reports)
				return output.PrintJSON(reports)
			}
			const maxInput = 16 << 20
			raw, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), maxInput+1))
			if err != nil {
				return err
			}
			var known map[string]string
			if len(raw) > maxInput || json.Unmarshal(raw, &known) != nil || known == nil {
				return errors.New("expected versions JSON object up to 16 MiB on stdin")
			}
			result, err := cirun.StatusForRoots("", roots, known)
			if err != nil {
				return err
			}
			show(result.Reports)
			return output.PrintJSON(result)
		},
	}
	status.Flags().BoolVar(&withTracker, "with-tracker", false, "Ask the tracker whether each reported item is open or closed, for runs of this checkout, its subprojects and --root")
	status.Flags().StringArrayVar(&roots, "root", nil, "Absolute request or execution root (repeatable)")
	status.Flags().BoolVar(&activeOnly, "active-only", false, "Return nonterminal or unknown receipts for --root, caching verified terminal file identities")
	status.Flags().BoolVar(&delta, "delta", false, "Read prior versions from stdin and emit changed receipts and added and removed versions")
	registerCommands(ciCmd, outputJSONDoc, status, &cobra.Command{
		Use: "logs <run-id>", Short: "Read an existing CI log without starting checks", Args: cobra.ExactArgs(1),
		Long: "Read the local log for an existing CI run ID. This read-only query does not load project configuration or execute checks. Use --json for a structured run_id and log document.",
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := cirun.ReadStoredLog("", args[0])
			if err != nil {
				return err
			}
			if jsonOutput {
				return output.PrintJSON(map[string]string{"run_id": args[0], "log": string(data)})
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	})
	var archiveID string
	var applyPolicy bool
	retention := &cobra.Command{
		Use: "log-retention", Short: "Preview local CI log storage and eligible archives as JSON", Args: cobra.NoArgs,
		Long: "Preview local CI log storage without running checks. Read $XDG_CONFIG_HOME/dva/ci-log-retention.json (default ~/.config/dva/ci-log-retention.json): success_days 7, failure_days 30, budget_mib 1024, automatic_success_limit 0 (disabled, up to 5 per invocation), automatic_input_mib 64 (1..1024 per batch). --apply-policy uses an incremental estimate, prefers oldest eligible successes over budget and largest otherwise, and rechecks each selected log over 4 KiB. Only verified space-saving archives replace originals. A normal inventory reads exact current usage. --archive RUN_ID replaces one eligible raw log with verified gzip. The original receipt path then requires dva ci logs RUN_ID. --dry-run never writes.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("archive") && archiveID == "" {
				return errors.New("expected an archive run ID")
			}
			var result cirun.LogInventory
			var err error
			if applyPolicy {
				result, err = cirun.ApplyLogPolicy("", dryRun, time.Now())
			} else {
				result, err = cirun.ManageLogs("", archiveID, dryRun, time.Now())
			}
			if err != nil {
				return err
			}
			return output.PrintJSON(result)
		},
	}
	retention.Flags().StringVar(&archiveID, "archive", "", "Compress one eligible run ID after checking its receipt")
	retention.Flags().BoolVar(&applyPolicy, "apply-policy", false, "Apply the configured success log batch limit")
	retention.MarkFlagsMutuallyExclusive("archive", "apply-policy")
	registerCommands(ciCmd, outputJSONDoc, retention)
	registerCommands(ciCmd, outputJSONDoc, newCIRunCommand(ciCmd))
	registerCommands(rootCmd, outputJSONDoc, ciCmd)
}

// Both submission and classification use the same flag types and defaults.
func bindQueueIntakeFlags(cmd *cobra.Command, queue *bool, head, base, purpose, series, priority *string, rerun *bool) {
	cmd.Flags().BoolVar(queue, "queue", false, "Queue the run: alone, record an asynchronous request of the committed head and exit; with --wait, wait for the window gate, the root and an identical run instead of failing busy. Requires a profile with admission")
	cmd.Flags().StringVar(purpose, "queue-purpose", "", "Asynchronous queue intent: required, user, or optional. Use --policy all for SHA-specific gates. User and release requests stay pinned")
	cmd.Flags().StringVar(priority, "priority", "", "Asynchronous queue priority: urgent, high, normal, low")
	cmd.Flags().StringVar(series, "queue-series", "", "Explicit optional feedback series across worktrees; requires --head and profile opt-in")
	cmd.Flags().StringVar(head, "head", "", "With --queue (no --wait), select a full commit ID instead of HEAD. Use --policy all to prevent replacement")
	cmd.Flags().StringVar(base, "base", "", "With --queue (no --wait), the full object name of the comparison commit")
	cmd.Flags().BoolVar(rerun, "rerun", false, "With --queue (no --wait), queue once more when the last identical request did not pass")
}

// checkQueueFlags enforces the queue flag combinations before anything is read.
// Each refusal is an untyped flag-shape error (exit 1, no document). Bare
// --queue is the asynchronous intake (dva TASK-637); --queue --wait is the
// synchronous queue, which runs the working copy, so it takes no --head or
// --rerun. --schedule only configures the wait, so it needs --wait.
func checkQueueFlags(cmd *cobra.Command) error {
	changed := func(name string) bool { return cmd.Flags().Changed(name) || cmd.InheritedFlags().Changed(name) }
	if changed("staged") {
		if !ciStaged || !ciQueue || changed("wait") || changed("head") || changed("executor") || changed("queue-series") || (changed("policy") && ciQueuePolicy != "all") {
			return errors.New("--staged requires asynchronous --queue without --head, --wait, --executor or --queue-series; only --policy all is supported")
		}
		if ciQueuePurpose != "required" && ciQueuePurpose != "user" {
			return errors.New("--staged requires --queue-purpose required or user")
		}
	}
	if changed("queue") && !ciQueue {
		return errors.New("--queue=false is not supported")
	}
	if !ciQueue {
		for _, name := range []string{"wait", "schedule", "executor", "head", "base", "rerun", "queue-purpose", "queue-series", "policy", "priority", "no-debounce"} {
			if changed(name) {
				return fmt.Errorf("--%s applies only with --queue", name)
			}
		}
		return nil
	}
	for _, name := range []string{"lookup", "dry-run", "plan", "static-only", "project"} {
		if changed(name) {
			return fmt.Errorf("--queue cannot be combined with --%s", name)
		}
	}
	if !changed("wait") {
		if changed("schedule") {
			return errors.New("--schedule applies only with --queue --wait")
		}
		if changed("queue-purpose") && ciQueuePurpose == "" {
			return errors.New("--queue-purpose requires a value")
		}
		if changed("queue-series") && ciQueueSeries == "" {
			return errors.New("--queue-series requires a value")
		}
		if changed("executor") && ciExecutor == "" {
			return errors.New("--executor requires a worker identity")
		}
		if changed("head") && ciHead == "" {
			return errors.New("--head requires a commit")
		}
		if changed("base") && ciBase == "" {
			return errors.New("--base requires a commit")
		}
		return nil
	}
	for _, name := range []string{"executor", "head", "base", "rerun", "queue-purpose", "queue-series", "policy", "priority", "no-debounce"} {
		if changed(name) {
			return fmt.Errorf("--wait cannot be combined with --%s: --queue --wait runs the working copy", name)
		}
	}
	scheduleSet := changed("schedule")
	if ciWait <= 0 {
		return errors.New("--wait requires a positive duration such as 30m")
	}
	if scheduleSet && ciSchedule == "" {
		return errors.New("--schedule requires a path")
	}
	return nil
}

// queueRequest reads the schedule and collects the request key inputs.
func queueRequest(c *config.Config, env *config.EnvInputReport) (cirun.QueueRequest, error) {
	path := ciSchedule
	if path == "" {
		path = os.Getenv(cirun.ScheduleEnv)
	}
	if path == "" {
		return cirun.QueueRequest{}, fmt.Errorf("--queue --wait requires a ci schedule: set --schedule or %s", cirun.ScheduleEnv)
	}
	schedule, err := cirun.ReadSchedule(path)
	if err != nil {
		return cirun.QueueRequest{}, err
	}
	source, err := ciKeySource(c, env)
	return cirun.QueueRequest{Wait: ciWait, Schedule: schedule, Key: source}, err
}

func ciKeySource(c *config.Config, env *config.EnvInputReport) (cirun.KeySource, error) {
	source := cirun.KeySource{ConfigFile: c.FilePath()}
	for _, e := range env.Entries {
		if e.Resolved == "" {
			return cirun.KeySource{}, fmt.Errorf("env_file %s did not resolve to a path", e.File)
		}
		source.EnvFiles = append(source.EnvFiles, cirun.EnvFileLocation{Path: e.Resolved, ParsedDigest: e.ParsedDigest(), Present: e.Status == config.EnvInputLoaded})
	}
	return source, nil
}

// Explicit routing keeps profiles with built-in command names addressable.
func newCIRunCommand(parent *cobra.Command) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run <profile>",
		Short: "Run a declared profile, including names reserved by CI commands",
		Long:  "Run exactly one declared CI profile with the same options as dva ci <profile>. For example, dva ci run history runs the project's history profile, while dva ci history only reads local receipts.",
		Args:  cobra.ExactArgs(1),
		RunE:  parent.RunE,
	}
	cmd.Flags().AddFlagSet(parent.Flags())
	return cmd
}

// Both the handler and the effect classifier validate scope without opening receipts.
func validateCIStatus(roots []string, activeOnly, delta bool) error {
	if activeOnly && (delta || len(roots) == 0) {
		return errors.New("--active-only requires --root and cannot be combined with --delta")
	}
	if delta && len(roots) == 0 {
		return errors.New("--delta requires --root")
	}
	for _, root := range roots {
		if !filepath.IsAbs(root) || strings.ContainsRune(root, 0) {
			return fmt.Errorf("CI status root must be absolute: %q", root)
		}
	}
	return nil
}
