package cli

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/cobra"
)

func newCIHistoryCommand(readStatus func(string) ([]cirun.Report, error)) *cobra.Command {
	return ciQueryCommand(false, readStatus)
}

func ciQueryCommand(stats bool, readStatus func(string) ([]cirun.Report, error)) *cobra.Command {
	var q cirun.HistoryQuery
	var since string
	var summary bool
	var goal time.Duration
	var fields string
	cmd := &cobra.Command{Use: "history", Short: "Inspect local CI receipts without running checks", Long: "Read local CI receipts for the current repository (current directory outside Git). Use --timing-summary for timing details. To execute a profile named history, use dva ci run history.", Args: cobra.NoArgs}
	if stats {
		cmd.Use = "stats"
		cmd.Flags().StringVar(&fields, "fields", "", "Select comma-separated JSON fields: "+statsFieldNames)
		cmd.Flags().DurationVar(&goal, "target-duration", 0, "Count successful timing samples exceeding a positive elapsed-time goal (report only)")
		cmd.Short = "Describe observed CI durations by recorded configuration"
		cmd.Long = "Show admission outcomes including timeouts across selected receipts. Repository selection excludes receipts without a repository ID. Use --root for an exact recorded path. Group successful local runs by host, executor, profile digest and step reuse. P50 requires 3 observations, P95 requires 20. Unknown tool caches preclude conclusions about regressions."
	} else {
		cmd.Flags().BoolVar(&summary, "timing-summary", false, "Show a bounded descriptive history summary")
	}
	f := cmd.Flags()
	f.StringVar(&q.Root, "root", "", "Exact recorded root")
	f.StringVar(&q.Profile, "profile", "full", "Exact recorded profile")
	f.StringVar(&q.RepositoryID, "repository-local-id", "", "Local clone identity or current")
	f.StringVar(&q.Status, "status", "", "Filter by recorded run status")
	f.IntVar(&q.Limit, "limit", 0, "Maximum results, newest first")
	f.StringVar(&since, "since", "", "Look back by a positive duration, e.g. 24h or 7d")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if stats && cmd.Flags().Changed("target-duration") && goal <= 0 {
			return errors.New("--target-duration must be positive")
		}
		project := stats && cmd.Flags().Changed("fields")
		if project && !validStatsFields(fields) {
			return fmt.Errorf("--fields requires distinct names from %s", statsFieldNames)
		}
		now := time.Now()
		query, err := resolveHistoryQuery(cmd, q, since, now)
		if err != nil {
			return err
		}
		var selection cirun.HistorySelection
		if readStatus != nil {
			reports, e := readStatus("")
			if e != nil {
				return e
			}
			selection.Runs = query.Filter(reports)
		} else {
			selection, err = query.Read(cmd.Context(), "")
			if err != nil {
				return err
			}
		}
		table := !jsonOutput && isTerminal(os.Stdout)
		if stats {
			if llmOutput || project {
				return output.PrintJSON(statsView(selection, goal, fields, llmOutput, agentRows))
			}
			result := cirun.DescribeTimingsWithGoal(selection, goal)
			if table {
				return printTimingStats(cmd.OutOrStdout(), result)
			}
			return output.PrintJSON(result)
		}
		if summary {
			result := selection.Summary(now)
			if table {
				return printHistorySummary(cmd.OutOrStdout(), result)
			}
			return output.PrintJSON(result)
		}
		if table {
			return printHistoryTable(cmd.OutOrStdout(), selection)
		}
		if query.RepositoryID != "" {
			result := cirun.AnalyzeRepositoryHistory(selection.Runs, query.RepositoryID, query.Profile)
			result.ProfileUnassigned = selection.Unassigned()
			return output.PrintJSON(result)
		}
		return output.PrintJSON(cirun.AnalyzeHistory(selection.Runs, query.Root, query.Profile))
	}
	return cmd
}

// parseSince returns the time a duration such as 24h or 7d before now.
func parseSince(since string, now time.Time) (time.Time, error) {
	if days, ok := strings.CutSuffix(since, "d"); ok {
		n, err := strconv.ParseUint(days, 10, 32)
		if err != nil {
			return time.Time{}, errors.New("--since expects a duration such as 24h or 7d")
		}
		since = fmt.Sprintf("%dh", n*24)
	}
	d, err := time.ParseDuration(since)
	if err != nil || d <= 0 {
		return time.Time{}, errors.New("--since expects a positive duration such as 24h or 7d")
	}
	return now.Add(-d), nil
}

func resolveHistoryQuery(cmd *cobra.Command, q cirun.HistoryQuery, since string, now time.Time) (cirun.HistoryQuery, error) {
	f := cmd.Flags()
	if f.Changed("root") && f.Changed("repository-local-id") {
		return q, errors.New("--root and --repository-local-id are mutually exclusive")
	}
	for _, name := range []string{"root", "repository-local-id", "profile", "status", "since"} {
		if f.Changed(name) && strings.TrimSpace(f.Lookup(name).Value.String()) == "" {
			return q, fmt.Errorf("--%s cannot be blank", name)
		}
	}
	switch q.Status {
	case "", "succeeded", "failed", "timed_out", "canceled", "stale", "running", "waiting", "busy", "unverified":
	default:
		return q, fmt.Errorf("unknown CI status %q", q.Status)
	}
	if f.Changed("limit") && (q.Limit <= 0 || q.Limit > 10000) {
		return q, errors.New("--limit must be between 1 and 10000")
	}
	if since != "" {
		at, err := parseSince(since, now)
		if err != nil {
			return q, err
		}
		q.Since = at
	}
	if q.Root == "" && (q.RepositoryID == "" || q.RepositoryID == "current") {
		cwd, err := os.Getwd()
		if err != nil {
			return q, err
		}
		id, err := cirun.RepositoryLocalID(cmd.Context(), cwd)
		if err != nil {
			if q.RepositoryID == "current" || cmd.Context().Err() != nil {
				return q, err
			}
			q.Root = cwd
		} else {
			q.RepositoryID = id
		}
	}
	if q.RepositoryID != "" && !regexp.MustCompile("^[a-f0-9]{64}$").MatchString(q.RepositoryID) {
		return q, errors.New("repository local ID must be current or 64 lowercase hexadecimal characters")
	}
	return q, nil
}

func init() {
	ciCmd.Long += "\n\nLocal receipt commands: history, show, compare, stats (read-only v1)"
	registerCommands(ciCmd, outputJSONDoc, newCIHistoryCommand(nil), ciQueryCommand(true, nil), ciDetailCommand(false), ciDetailCommand(true))
}
