package cli

import (
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

type pruneDocument struct {
	cirun.PruneReport
	Mode     string `json:"mode"`
	Age      string `json:"older_than,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Detail   string `json:"detail,omitempty"`
	ExitCode int    `json:"exit_code"`
}

func init() { registerCommands(ciQueueCmd, outputJSONDoc, queuePruneCommand()) }

func queuePruneCommand() *cobra.Command {
	var plan bool
	var apply, report string
	var age time.Duration
	cmd := &cobra.Command{
		Use: "prune", Short: "Preview old optional requests, apply a pinned plan, or review retained cancellations",
		Long: "By default, preview optional pending requests across all local repositories for this user. Review the IDs before passing the exact SHA-256 digest to --apply. Never removes history. A changed plan is refused. On a store error check --report before planning again.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cmd.Flags()
			applying, reporting := flags.Changed("apply"), flags.Changed("report")
			if (applying && reporting) || (flags.Changed("plan") && (applying || reporting || !plan)) {
				return errors.New("choose one of --plan, --apply or --report")
			}
			if age < 24*time.Hour || (reporting && flags.Changed("older-than")) {
				return errors.New("--older-than requires at least 24h and applies only to planning or applying")
			}
			if applying && dryRun {
				return errors.New("--dry-run cannot apply a plan")
			}
			if applying || reporting {
				digest := apply
				if reporting {
					digest = report
				}
				b, err := hex.DecodeString(digest)
				if err != nil || len(b) != 32 || digest != strings.ToLower(digest) {
					return errors.New("expected a lowercase SHA-256 plan digest")
				}
			}
			if applying {
				if err := requireLocalQueueOwner(); err != nil {
					return err
				}
			}
			return runQueuePrune(cmd, age, apply, report)
		},
	}
	cmd.Flags().BoolVar(&plan, "plan", false, "Preview only (default)")
	cmd.Flags().DurationVar(&age, "older-than", 24*time.Hour, "Minimum age of optional requests (at least 24h)")
	cmd.Flags().StringVar(&apply, "apply", "", "Cancel only the candidates of this exact plan digest")
	cmd.Flags().StringVar(&report, "report", "", "List retained owner cancellations for a plan digest")
	return cmd
}

func runQueuePrune(cmd *cobra.Command, age time.Duration, apply, report string) error {
	doc := pruneDocument{Mode: "plan", Age: age.String()}
	if apply != "" {
		doc.Mode = "apply"
	}
	if report != "" {
		doc.Mode = "report"
		doc.Age = ""
		doc.Digest = report
		doc.Cancelled = []string{}
	}
	store, err := requestStore()
	if err == nil {
		if report != "" {
			var rows []cirun.QueueRequestRecord
			rows, err = store.List(true)
			for _, r := range rows {
				if r.UID == os.Getuid() && r.State == cirun.RequestCancelled && r.Reason == "cancelled_by_owner" && r.CancelDetail == "queue prune plan "+report {
					doc.Cancelled = append(doc.Cancelled, r.ID)
				}
			}
			sort.Strings(doc.Cancelled)
		} else {
			doc.PruneReport, err = store.Prune(time.Now(), age, apply)
		}
	}
	switch {
	case errors.Is(err, cirun.ErrPrunePlanChanged):
		doc.ExitCode, doc.Reason = 2, "plan_changed"
	case err != nil:
		doc.ExitCode, doc.Reason, doc.Detail = 5, "store_error", err.Error()
	}
	line := fmt.Sprintf("%s digest=%s candidates=%v excluded=%v cancelled=%v", doc.Mode, doc.Digest, doc.Candidates, doc.Excluded, doc.Cancelled)
	if doc.Reason != "" {
		line += " " + doc.Reason
	}
	if doc.Detail != "" {
		line += " " + doc.Detail
	}
	return printRequestDocument(cmd.OutOrStdout(), doc, line, doc.ExitCode)
}
