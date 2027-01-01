package cli

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/outrelay"
)

// `dva ci queue drain` (dva TASK-639) runs the host's pending asynchronous CI
// requests once, in queue order, under the CI schedule and a queue-pool
// lease it holds itself, and stops with one document. The body is
// cirun.DrainQueue; this file resolves the flags and prints the document.

// Test seam: the drain itself.
var queueDrain = cirun.DrainQueue

var queueDrainSchedule, queueDrainPolicy string

// queueDrainLine is the text form of the stop document.
func queueDrainLine(doc cirun.DrainDocument) string {
	var b strings.Builder
	fmt.Fprintf(&b, "drain %s", doc.State)
	if doc.StopReason != "" {
		fmt.Fprintf(&b, " (stop reason %s)", doc.StopReason)
	}
	if doc.DryRun {
		b.WriteString(" dry-run")
	}
	p := doc.Processed
	fmt.Fprintf(&b, ": ran %d joined %d skipped %d held %d", p.Ran, p.Joined, p.Skipped, p.Held)
	if doc.Detail != "" {
		fmt.Fprintf(&b, ": %s", doc.Detail)
	}
	for _, turn := range doc.ShortTurns {
		fmt.Fprintf(&b, "\nshort-turn %s head=%s reason=%s", turn.At.Format(time.RFC3339Nano), turn.Head, turn.Reason)
		if turn.Selected != "" {
			fmt.Fprintf(&b, " selected=%s", turn.Selected)
		}
	}
	for _, c := range doc.Candidates {
		fmt.Fprintf(&b, "\ncandidate %s %s %s", c.RequestID, c.Profile, c.Decision)
	}
	for _, r := range doc.Retained {
		fmt.Fprintf(&b, "\nretained %s: %s", r.Path, r.Reason)
	}
	return b.String()
}

func runQueueDrain(cmd *cobra.Command) error {
	var yieldAt time.Time
	if cmd.Flags().Changed("yield-at") {
		raw, err := cmd.Flags().GetString("yield-at")
		if err != nil {
			return err
		}
		yieldAt, err = time.Parse(time.RFC3339, raw)
		if err != nil || yieldAt.IsZero() {
			return fmt.Errorf("--yield-at requires a nonzero RFC3339 timestamp with an explicit time zone")
		}
	}
	var fit bool
	if cmd.Flags().Changed("fit-before-yield") {
		var err error
		fit, err = cmd.Flags().GetBool("fit-before-yield")
		if err != nil {
			return err
		}
		if fit && yieldAt.IsZero() {
			return fmt.Errorf("--fit-before-yield requires --yield-at")
		}
	}
	policyPath, policyErr := resolveResourcePolicyPath(queueDrainPolicy)
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	surviveClosedConsole()
	// As in dva ci, step output must not wait for the console.
	console := outrelay.New(cmd.ErrOrStderr())
	doc := queueDrain(ctx, cirun.DrainOptions{
		PolicyPath: policyPath, PolicyError: policyErr, SchedulePath: queueDrainSchedule,
		YieldAt: yieldAt, FitBeforeYield: fit, DryRun: dryRun, Output: console,
	})
	interrupted := ctx.Err() != nil
	stop()
	if err := console.Finish(); err != nil {
		// The exit code reports the drain, so the console error goes to the detail.
		if doc.Detail != "" {
			doc.Detail += "; "
		}
		doc.Detail += "write drain console output: " + err.Error()
	}
	err := printRequestDocument(cmd.OutOrStdout(), doc, queueDrainLine(doc), doc.ExitCode)
	if doc.Processed.Ran > 0 && !interrupted && !dryRun {
		exportAfterRun(cmd)
	}
	return err
}

func init() {
	drainCmd := &cobra.Command{
		Use:   "drain",
		Short: "Run the host's pending queued CI requests once, under the CI schedule",
		Long: "Take pending dva ci --queue requests in order of entry into the queue, including the time of any retry, and give each a fresh work tree of its head under the host state directory. Read its head config there, join a synchronous run of the same key when one finished, and otherwise run it under a queue-pool lease the drain holds itself. " +
			"It reads the CI schedule (--schedule or $" + cirun.ScheduleEnv + ") and the resource policy (--policy or $DVA_RESOURCE_POLICY), refuses DVA_FILE, DVA_DEADLINE, DVA_TIME_BUDGET_SECONDS, DVA_RESOURCE_SUPERVISED and DVA_CI_PARENT_RUN, and only one drain runs at a time. DVA_CI_SUPERVISOR is refused unless --dry-run is set. " +
			"--dry-run shows each pending request's decision and changes nothing. Step output goes to standard error; standard output carries one stop document. " +
			"Exit 0 for load_high, idle, deferred, contended, already_running, self_quarantined and ready (dry run); 3 for quarantine_blocked, join_check_error and worktree_retained; 4 for signaled; 2 for config_error; 5 for store_error. A request's own result is never the exit code.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !dryRun {
				if err := requireLocalQueueOwner(); err != nil {
					return err
				}
			}
			return runQueueDrain(cmd)
		},
	}
	drainCmd.Flags().StringVar(&queueDrainSchedule, "schedule", "", "Absolute path of the CI schedule file (default $"+cirun.ScheduleEnv+")")
	drainCmd.Flags().StringVar(&queueDrainPolicy, "policy", "", "Absolute host policy path (or DVA_RESOURCE_POLICY)")
	drainCmd.Flags().Bool("fit-before-yield", false, "Require admission, execution and grace to fit before --yield-at")
	drainCmd.Flags().String("yield-at", "", "Stop admitting new requests at this RFC3339 time without interrupting a running request")
	registerCommands(ciQueueCmd, outputJSONDoc, drainCmd)
}
