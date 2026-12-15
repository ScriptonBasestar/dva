package cli

import (
	"errors"
	"os"
	"regexp"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/cobra"
)

func newCIHistoryCommand(readStatus func(string) ([]cirun.Report, error)) *cobra.Command {
	var root, profile, repositoryID string
	var summary bool
	cmd := &cobra.Command{Use: "history", Short: "Inspect local CI receipts without running checks", Long: "Read local CI receipts for the current repository (current directory outside Git). Use --summary for timing statistics. To execute a profile named history, use dva ci run history.", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("root") && cmd.Flags().Changed("repository-local-id") {
				return errors.New("--root and --repository-local-id are mutually exclusive")
			}
			if strings.TrimSpace(profile) == "" || (cmd.Flags().Changed("root") && strings.TrimSpace(root) == "") || (cmd.Flags().Changed("repository-local-id") && strings.TrimSpace(repositoryID) == "") {
				return errors.New("ci history selectors and profile must not be blank")
			}
			if root == "" && repositoryID == "" {
				cwd, err := os.Getwd()
				if err != nil {
					return err
				}
				repositoryID, err = cirun.RepositoryLocalID(cmd.Context(), cwd)
				if err != nil {
					root = cwd
				}
			}
			if repositoryID == "current" {
				cwd, err := os.Getwd()
				if err != nil {
					return err
				}
				repositoryID, err = cirun.RepositoryLocalID(cmd.Context(), cwd)
				if err != nil {
					return err
				}
			}
			if repositoryID != "" && !regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(repositoryID) {
				return errors.New("repository local ID must be current or 64 lowercase hexadecimal characters")
			}
			if summary {
				result, err := cirun.ReadHistorySummary(cmd.Context(), "", root, repositoryID, profile)
				if err != nil {
					return err
				}
				return output.PrintJSON(result)
			}
			r, err := readStatus("")
			if err != nil {
				return err
			}
			if repositoryID != "" {
				return output.PrintJSON(cirun.AnalyzeRepositoryHistory(r, repositoryID, profile))
			}
			return output.PrintJSON(cirun.AnalyzeHistory(r, root, profile))
		},
	}
	cmd.Flags().StringVar(&root, "root", "", "Exact recorded root")
	cmd.Flags().StringVar(&profile, "profile", "full", "Exact recorded profile")
	cmd.Flags().StringVar(&repositoryID, "repository-local-id", "", "Local clone identity or current")
	cmd.Flags().BoolVar(&summary, "summary", false, "Read a bounded descriptive history summary")
	return cmd
}

func init() {
	ciCmd.AddCommand(newCIHistoryCommand(cirun.Status))
}
