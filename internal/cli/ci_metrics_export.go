package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
	"github.com/ScriptonBasestar/dva/internal/output"
)

// metricsExportBudget is the longest an automatic export can hold a finished command.
const metricsExportBudget = 5 * time.Second

func init() { registerCommands(ciCmd, outputTextDoc, newCIMetricsExportCommand()) }

// Test seam: the package's TestMain replaces it, so no test reads the developer's settings.
var exportAfterRun = exportFinishedRuns

// Test seam: receipts are in the host state directory, which no environment can move.
var exportMetrics = cirun.ExportMetrics

// exportFinishedRuns sends finished runs once a command has printed its verdict. A failure is
// one line on stderr: neither the verdict nor the exit code depends on a metrics store.
func exportFinishedRuns(cmd *cobra.Command) {
	// The outermost run sends for the runs nested in it.
	if os.Getenv(config.CIParentRunEnv) != "" {
		return
	}
	limit, err := deadline.FromEnvironment()
	if err != nil {
		return // The run has already reported the unusable deadline.
	}
	// The command's own context has ended, and its signal handling with it.
	ctx, stop := signal.NotifyContext(context.WithoutCancel(compareContext(cmd)), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, metricsExportBudget-cirun.MetricsExportGrace)
	defer cancel()
	ctx, unbind := limit.Bound(ctx)
	defer unbind()
	_, err = exportMetrics(ctx, cirun.MetricsExportOptions{Automatic: true})
	if err == nil || errors.Is(err, cirun.ErrMetricsNotConfigured) || errors.Is(err, cirun.ErrMetricsBusy) {
		return
	}
	_, _ = io.WriteString(cmd.ErrOrStderr(), metricsWarning(err))
}

// metricsWarning is one line, although joined errors hold line breaks.
func metricsWarning(err error) string {
	reason := strings.ReplaceAll(err.Error(), "\n", "; ")
	return "warning: CI metrics were not sent, and the result above is unchanged: " + reason + "\n"
}

func newCIMetricsExportCommand() *cobra.Command {
	var since string
	cmd := &cobra.Command{
		Use: "metrics-export", Short: "Send the timings of finished CI runs to the metrics store Grafana reads", Args: cobra.NoArgs,
		Long: "Send run and step timings of finished CI runs to a metrics store that Grafana reads, without running checks. " +
			"Settings come from $XDG_CONFIG_HOME/dva/ci-metrics-export.json (default ~/.config/dva/ci-metrics-export.json), never from dva.yml: " +
			"provider (victoriametrics), url, and optionally token_env (the name of the variable holding a bearer token), ca_file and insecure_http. " +
			"Without that file nothing is sent. With it, dva ci and dva ci queue drain also send after they finish, and a failed delivery never changes their verdict or exit code. " +
			"Only runs that finished after the file was written for its url are sent, and later edits with the same url keep that start; --since also sends earlier ones. " +
			"A sent run is recorded and not sent to the same url again, unless the reply is lost or the record cannot be written. Switching to another url starts over, and runs in temporary directories are left out. --dry-run prints a sample and sends nothing.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			opts := cirun.MetricsExportOptions{DryRun: dryRun}
			if cmd.Flags().Changed("since") {
				at, err := parseSince(since, time.Now())
				if err != nil {
					return err
				}
				opts.Since = at
			}
			ctx, stop := lifecycleSignalContext(cmd)
			defer stop()
			result, err := cirun.ExportMetrics(ctx, opts)
			if errors.Is(err, cirun.ErrMetricsNotConfigured) {
				path, pathErr := cirun.MetricsConfigPath()
				return errors.Join(fmt.Errorf("%w: create %s", err, path), pathErr)
			}
			if err != nil {
				if result.Runs > 0 {
					err = fmt.Errorf("%w (%d runs were sent before this)", err, result.Runs)
				}
				return err
			}
			if jsonOutput {
				return output.PrintJSON(result)
			}
			return printMetricsExport(cmd.OutOrStdout(), result)
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "Also send runs that finished within this duration, such as 24h or 7d")
	return cmd
}

func printMetricsExport(w io.Writer, r cirun.MetricsExportResult) error {
	verb := "sent"
	if r.DryRun {
		verb = "would send"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %d runs (%d samples) to %s; left out %d, unreadable %d\n", verb, r.Runs, r.Samples, r.Destination, r.Skipped, r.Unreadable)
	for _, line := range r.Preview {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	if more := r.Samples - len(r.Preview); r.DryRun && more > 0 {
		fmt.Fprintf(&b, "... %d more samples\n", more)
	}
	_, err := io.WriteString(w, b.String())
	return err
}
