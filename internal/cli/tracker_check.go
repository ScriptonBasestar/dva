package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

var trackerCheckCmd = &cobra.Command{
	Use:   "check",
	Short: "Check the tracker settings and credentials without writing",
	Long: `Validate the tracker: block and ask the tracker who the credentials belong to. Nothing is
created or changed, and no credential value is printed. It works when no event is enabled.

With provider command this runs the program of tracker.command.check. With provider github or
gitlab it reads the account of the token and its rights on the project, and with provider jira
the account and its permissions in the project. The exit status is not 0
when the block is missing or invalid, a token variable is not set, or the tracker refuses.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := loadConfig()
		if err != nil {
			return err
		}
		return checkTracker(cmd, c)
	},
}

type trackerCheckReport struct {
	Provider        string   `json:"provider"`
	ProjectKey      string   `json:"project_key"`
	Principal       string   `json:"principal"`
	FindStates      string   `json:"find_states"`
	FindConsistency string   `json:"find_consistency"`
	Status          bool     `json:"status"`
	Notes           []string `json:"notes"`
}

func checkTracker(cmd *cobra.Command, c *config.Config) (err error) {
	if err := trackerConfigured(c); err != nil {
		return err
	}
	redactor, notes := newTrackerRedactor(collectTrackerSecrets(c), []string{c.FileDir()})
	client, err := openTracker(c, redactor)
	if err != nil {
		return trackerCheckFailure(err, notes)
	}
	ctx, finish, err := lifecycleCommandContext(cmd, nil)
	if err != nil {
		return err
	}
	defer finish(&err)
	result, err := client.Check(ctx, c.Tracker.ProjectKey)
	if err != nil {
		return trackerCheckFailure(err, notes)
	}
	report := trackerCheckReport{
		Provider: c.Tracker.Provider, ProjectKey: c.Tracker.ProjectKey, Principal: result.Principal,
		FindStates: result.FindStates, FindConsistency: string(result.FindConsistency), Status: result.HasStatus,
		Notes: append(append([]string{}, notes...), result.Warnings...),
	}
	if jsonOutput {
		return writeResult(cmd, report)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "tracker check passed\nprovider: %s\nproject key: %s\n", report.Provider, report.ProjectKey)
	if report.Principal != "" {
		fmt.Fprintf(&b, "principal: %s\n", report.Principal)
	}
	fmt.Fprintf(&b, "find states: %s\nfind consistency: %s\nstatus operation: %t\n",
		report.FindStates, report.FindConsistency, report.Status)
	for _, note := range report.Notes {
		fmt.Fprintf(&b, "note: %s\n", note)
	}
	_, err = io.WriteString(cmd.OutOrStdout(), b.String())
	return err
}

// trackerCheckFailure adds the notes and the redacted stderr of a tracker command to err.
func trackerCheckFailure(err error, notes []string) error {
	err = fmt.Errorf("tracker check failed: %w", err)
	for _, note := range notes {
		err = fmt.Errorf("%w\nnote: %s", err, note)
	}
	if failure, ok := errors.AsType[*tracker.Error](err); ok && failure.Stderr != "" {
		err = fmt.Errorf("%w\nstderr of the command:\n%s", err, failure.Stderr)
	}
	return err
}
