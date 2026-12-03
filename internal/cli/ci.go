package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	dvaexec "github.com/ScriptonBasestar/dva/internal/exec"
	"github.com/ScriptonBasestar/dva/internal/output"
)

var ciProject, ciSubproject string
var ciEvent, ciTarget string
var ciFresh bool
var ciLookup bool
var ciPlan bool
var ciStaticOnly bool
var runCI = cirun.Run

// The supervisor runs this same DVA binary, which honours DVA_DEADLINE itself, so the hand-off
// replaces the process even under DVA_DEADLINE (after refusing an invalid or expired value).
var replaceCIProcess = dvaexec.ReplaceProcessArgv

const ciSupervisorEnv = "DVA_CI_SUPERVISOR"

var ciCmd = &cobra.Command{
	Use:   "ci [profile]",
	Short: "Run budgeted CI checks (default: commit), with scoped exclusion",
	Long:  "Run a declared ci.profiles entry. Commit checks warn after five minutes and have a ten-minute maximum. Full checks require an explicit timeout. A concurrent CI that has the same owning config directory or declared shared lock returns busy instead of starting. Use --dry-run to inspect the resolved profile without executing checks. --project runs a declared subproject's own profile in its directory; --subproject runs this root's profile and exports the declared subproject name to its steps as DVA_CI_SUBPROJECT.",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		startedAt := time.Now()
		if ciEvent == "" && ciTarget != "" {
			return errors.New("--target requires --event")
		}
		if ciEvent != "" && len(args) != 0 {
			return errors.New("--event cannot be combined with an explicit profile")
		}
		if ciStaticOnly && (ciEvent != "" || ciTarget != "") {
			return errors.New("--static-only cannot be combined with --event or --target")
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
			for _, name := range []string{"lookup", "fresh", "project", "subproject", "dry-run", "debug"} {
				if cmd.Flags().Changed(name) || cmd.InheritedFlags().Changed(name) {
					return fmt.Errorf("--plan cannot be combined with --%s", name)
				}
			}
		}
		if ciLookup && dryRun {
			return errors.New("--lookup and --dry-run are separate read-only operations")
		}
		if ciStaticOnly && (ciLookup || dryRun || ciFresh || ciProject != "" || ciSubproject != "") {
			return errors.New("--static-only cannot be combined with CI execution or preview options")
		}
		if ciStaticOnly {
			for _, name := range []string{"lookup", "fresh", "project", "subproject", "dry-run", "debug"} {
				if cmd.Flags().Changed(name) || cmd.InheritedFlags().Changed(name) {
					return fmt.Errorf("--static-only cannot be combined with --%s", name)
				}
			}
		}
		if supervisor, configured := os.LookupEnv(ciSupervisorEnv); configured && !dryRun && !ciLookup && !ciPlan {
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
		c, err = ciOwner(c, ciProject)
		if err != nil {
			return err
		}
		name := "commit"
		if len(args) != 0 {
			name = args[0]
		}
		var selection *config.CIStageBinding
		if ciEvent != "" {
			binding, err := c.ResolveCIStage(ciEvent, ciTarget)
			if err != nil {
				return err
			}
			selection = &binding
			name = binding.Profile
		}
		profile, err := c.ResolveCIProfile(name)
		if err != nil {
			return err
		}
		if ciPlan {
			external, err := ciExternalDeadlinePreview(&profile, time.Now(), startedAt)
			if err != nil {
				return err
			}
			return printCIPlan(name, profile, selection, external)
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
		defer stop()
		if !dryRun && !ciLookup {
			deadlineOpts := cirun.Options{Profile: profile, StartedAt: startedAt}
			var cancel context.CancelFunc
			ctx, cancel, err = cirun.BindDeadline(ctx, &deadlineOpts)
			if err != nil {
				return err
			}
			defer cancel()
		}
		owned := newOwnedConfigEnvironment(c)
		if err := context.Cause(ctx); err != nil {
			return err
		}
		if err := envIncompleteError(owned.report); err != nil {
			return err
		}
		// The preview prints the Options Run would receive, so the dry-run test
		// also covers the flag-to-Options wiring.
		opts := cirun.Options{Root: c.FileDir(), ProfileName: name, Subproject: ciSubproject, Profile: profile, Selection: selection, Env: owned.env.EnvSlice(), Fresh: ciFresh || profile.Fresh, StartedAt: startedAt}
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
			external, err := ciExternalDeadlinePreview(&profile, time.Now(), startedAt)
			if err != nil {
				return err
			}
			return output.PrintJSON(struct {
				config.CIProfile
				Subproject       string              `json:"subproject,omitempty"`
				Workers          []cirun.StepWorkers `json:"workers"`
				ExternalDeadline *ciDeadlinePreview  `json:"external_deadline,omitempty"`
			}{profile, opts.Subproject, workers, external})
		}
		if ciLookup {
			report, err := cirun.Lookup(ctx, opts)
			if err != nil {
				return err
			}
			return output.PrintJSON(report)
		}
		writer := cmd.OutOrStdout()
		if jsonOutput {
			writer = cmd.ErrOrStderr()
		}
		opts.Output = writer
		report, runErr := runCI(ctx, opts)
		runErr = markExternalDeadline(report, runErr)
		if jsonOutput {
			if err := output.PrintJSON(report); err != nil {
				return err
			}
		} else if report.ID != "" {
			_, printErr := fmt.Fprintf(cmd.OutOrStdout(), "CI %s: %s (%s)\n", report.ID, report.Status, report.Duration)
			runErr = errors.Join(runErr, printErr)
		}
		return runErr
	},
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
	children, err := config.LoadSubprojects(c.FileDir(), map[string]config.SubprojectConfig{project: sub})
	if err != nil {
		return nil, err
	}
	return children[project], nil
}

func init() {
	ciCmd.GroupID = "core"
	ciCmd.Flags().StringVar(&ciEvent, "event", "", "Select a declared CI event (commit, merge, rebase, deploy)")
	ciCmd.Flags().StringVar(&ciTarget, "target", "", "Exact target branch or deployment environment for --event")
	ciCmd.Flags().BoolVar(&ciLookup, "lookup", false, "Inspect current step reuse eligibility without executing checks or writing CI state")
	ciCmd.Flags().BoolVar(&ciPlan, "plan", false, "Inspect CI declarations without loading the project environment or executing commands")
	ciCmd.Flags().BoolVar(&ciStaticOnly, "static-only", false, "Run the registered host static provider independently of project CI commands")
	ciCmd.Flags().BoolVar(&ciFresh, "fresh", false, "Execute all steps without result reuse; exports DVA_CI_FRESH=1 for project-owned test caches")
	ciCmd.Flags().StringVar(&ciProject, "project", "", "Run a declared subproject's own CI profile")
	ciCmd.Flags().StringVar(&ciSubproject, "subproject", "", "Run this root's CI profile with a declared subproject's name exported as "+config.CISubprojectEnv)
	ciCmd.AddCommand(&cobra.Command{
		Use: "status", Short: "List CI run receipts on this machine", Args: cobra.NoArgs,
		Long: "List local CI receipts, including the active execution. This read-only query does not load the current project's configuration or start checks. An interrupted running receipt is reported as stale when its owning lock is no longer held.",
		RunE: func(cmd *cobra.Command, args []string) error {
			reports, err := cirun.Status("")
			if err != nil {
				return err
			}
			return output.PrintJSON(reports)
		},
	}, &cobra.Command{
		Use: "logs <run-id>", Short: "Read an existing CI log without starting checks", Args: cobra.ExactArgs(1),
		Long: "Read the local log for an existing CI run ID. This read-only query does not load project configuration or execute checks. Use --json for a structured run_id and log document.",
		RunE: func(cmd *cobra.Command, args []string) error {
			data, err := cirun.ReadLog("", args[0])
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
	rootCmd.AddCommand(ciCmd)
}
