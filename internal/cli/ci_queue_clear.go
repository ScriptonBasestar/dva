package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

type clearDocument struct {
	cirun.ClearReport
	Mode           string `json:"mode"`
	Scope          string `json:"scope"`
	Repository     string `json:"repository"`
	CandidateCount int    `json:"candidate_count"`
	ChangedCount   int    `json:"changed_count"`
	ExitCode       int    `json:"exit_code"`
	Reason         string `json:"reason,omitempty"`
	Detail         string `json:"detail,omitempty"`
}

func init() { registerCommands(ciQueueCmd, outputJSONDoc, queueClearCommand()) }

var clearAutomationEnv = []string{"CE_TASK_ACTOR", "CODEX_THREAD_ID", "CODEX_CI", "CI", "GITHUB_ACTIONS", ciSupervisorEnv, "DVA_CI_PARENT_RUN", "DVA_RESOURCE_SUPERVISED"}

func requireManualClear() error {
	if err := requireLocalQueueOwner(); err != nil {
		return err
	}
	if detectAgentEnvironment() {
		return errors.New("queue clear --apply requires a human terminal outside an agent")
	}
	for _, name := range clearAutomationEnv {
		if _, ok := os.LookupEnv(name); ok {
			return fmt.Errorf("queue clear --apply refused in automation (%s)", name)
		}
	}
	return nil
}

func queueClearCommand() *cobra.Command {
	var plan, apply, allRepos bool
	var scope string
	cmd := &cobra.Command{
		Use: "clear", Short: "Preview queue cleanup or confirm it manually on a terminal",
		Long: "Defaults to a preview for this local clone, including linked worktrees. All ages and purposes (including required and user) are eligible. Running and claimed requests are protected. Deletion includes queue JUnit files and is irreversible.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if scope != "pending" && scope != "finished" && scope != "all" {
				return errors.New("--scope must be pending, finished or all")
			}
			if (cmd.Flags().Changed("plan") && (!plan || apply)) || (apply && dryRun) {
				return errors.New("choose preview or --apply without --plan or --dry-run")
			}
			if apply {
				if err := requireManualClear(); err != nil {
					return err
				}
			}
			repo := "all"
			if !allRepos {
				cwd, err := os.Getwd()
				if err != nil {
					return err
				}
				repo, err = cirun.RepositoryLocalID(cmd.Context(), cwd)
				if err != nil {
					return fmt.Errorf("resolve current local repository: %w", err)
				}
			}
			return runQueueClear(cmd, scope, repo, apply)
		},
	}
	cmd.Flags().StringVar(&scope, "scope", "pending", "pending cancels and retains history, finished deletes terminal records, all deletes both")
	cmd.Flags().BoolVar(&allRepos, "all-repositories", false, "Include all local repositories of the current user")
	cmd.Flags().BoolVar(&plan, "plan", false, "Preview only (default)")
	cmd.Flags().BoolVar(&apply, "apply", false, "Confirm on the controlling terminal with y/yes or n/no (default no)")
	return cmd
}

func runQueueClear(cmd *cobra.Command, scope, repo string, apply bool) error {
	doc := clearDocument{Mode: "plan", Scope: scope, Repository: repo}
	if apply {
		doc.Mode = "apply"
	}
	store, err := requestStore()
	if err == nil {
		doc.ClearReport, err = store.ClearQueue(time.Now(), scope, repo, "")
	}
	if err == nil && apply && len(doc.Candidates) > 0 {
		if confirmErr := confirmQueueClear(doc); confirmErr != nil {
			doc.ExitCode, doc.Reason, doc.Detail = 2, "confirmation_required", confirmErr.Error()
		} else if ctxErr := cmd.Context().Err(); ctxErr != nil {
			return ctxErr
		} else {
			doc.ClearReport, err = store.ClearQueue(time.Now(), scope, repo, doc.Digest)
		}
	}
	if errors.Is(err, cirun.ErrClearPlanChanged) {
		doc.ExitCode, doc.Reason = 2, "plan_changed"
	} else if err != nil {
		doc.ExitCode, doc.Reason, doc.Detail = 5, "store_error", err.Error()
	}
	doc.CandidateCount, doc.ChangedCount = len(doc.Candidates), len(doc.Changed)
	line := fmt.Sprintf("%s scope=%s repository=%s candidates=%d states=%v excluded=%v changed=%d", doc.Mode, scope, repo, doc.CandidateCount, doc.States, doc.Excluded, doc.ChangedCount)
	if doc.Reason != "" {
		line += " " + doc.Reason + " " + doc.Detail
	}
	return printRequestDocument(cmd.OutOrStdout(), doc, line, doc.ExitCode)
}

func confirmQueueClear(doc clearDocument) (err error) {
	tty, err := bridgeOpenTTY()
	if err != nil {
		return fmt.Errorf("open controlling terminal: %w", err)
	}
	defer func() { err = errors.Join(err, tty.Close()) }()
	if _, err = tty.WriteString(queueClearPrompt(doc)); err != nil {
		return err
	}
	line, err := bufio.NewReader(tty).ReadString('\n')
	if err != nil {
		return fmt.Errorf("read confirmation: %w", err)
	}
	return queueClearReply(line)
}

// On a Korean two-set keyboard y/n type ㅛ/ㅜ. Require a complete
// affirmative answer, never a prefix, flag, or precomputed digest.
func queueClearReply(line string) error {
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes", "ㅛ", "ㅛㄷㄴ", "ㅛㄸㄴ", "예", "네":
		return nil
	case "", "n", "no", "ㅜ", "ㅜㅐ", "ㅜㅒ", "아니오", "아니요":
		return errors.New("declined, no requests changed")
	default:
		return errors.New("expected y/yes or n/no, no requests changed")
	}
}

func queueClearPrompt(doc clearDocument) string {
	action := "Permanently delete finished records and their JUnit files. This cannot be undone."
	switch doc.Scope {
	case "pending":
		action = "Cancel pending requests and keep their history."
	case "all":
		action = "Permanently delete pending requests, finished records and their JUnit files. This cannot be undone."
	}
	counts := make([]string, 0, len(doc.States))
	for state, count := range doc.States {
		counts = append(counts, fmt.Sprintf("%s=%d", state, count))
	}
	sort.Strings(counts)
	return fmt.Sprintf("%s\nRepository=%s  Requests=%d (%s)\nIncludes required and user requests. Running and claimed requests are protected.\nProceed? [y/N] (yes/no, 예/아니요) ", action, doc.Repository, len(doc.Candidates), strings.Join(counts, ", "))
}
