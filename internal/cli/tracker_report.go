package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/config"
	dvaexec "github.com/ScriptonBasestar/dva/internal/exec"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// trackerResultLimit is the result of an item over tracker.limits.max_items_per_run.
const trackerResultLimit = "skipped: limit"

// The values of --report. A bare --report sends.
const (
	reportSend    = "send"
	reportPreview = "preview"
)

// addReportFlag adds --report to a command. Its value is optional, so it is written with "=".
func addReportFlag(cmd *cobra.Command, target *string) {
	cmd.Flags().StringVar(target, "report", "", "Report failures to the configured tracker; --report=preview sends nothing")
	cmd.Flags().Lookup("report").NoOptDefVal = reportSend
}

// checkReportMode accepts a bare --report and --report=preview.
func checkReportMode(cmd *cobra.Command, mode string) error {
	if cmd.Flags().Changed("report") && mode != reportSend && mode != reportPreview {
		return fmt.Errorf("--report takes no value or =preview, not %q", mode)
	}
	return nil
}

// trackerAdapters maps tracker.provider to its adapter. The config has passed trackerConfigured.
// A constructor contacts nothing and returns a *tracker.Error for a missing token variable.
var trackerAdapters = map[string]func(c *config.Config) (tracker.Adapter, error){
	config.TrackerProviderCommand: newCommandTracker,
	config.TrackerProviderGitHub:  newGitHubTracker,
	config.TrackerProviderGitLab:  newGitLabTracker,
	config.TrackerProviderJira:    newJiraTracker,
}

func newCommandTracker(c *config.Config) (tracker.Adapter, error) {
	p := c.Tracker.Command
	return tracker.NewCommand(tracker.CommandOptions{
		Argv: map[tracker.Operation][]string{
			tracker.OperationCheck:   p.Check,
			tracker.OperationFind:    p.Find,
			tracker.OperationCreate:  p.Create,
			tracker.OperationComment: p.Comment,
			tracker.OperationReopen:  p.Reopen,
			tracker.OperationStatus:  p.Status,
		},
		Env: p.Env, SecretEnv: p.SecretEnv, LookupEnv: os.LookupEnv,
		Run: func(ctx context.Context, process tracker.Process) (tracker.ProcessResult, error) {
			result, err := dvaexec.RunBounded(ctx, dvaexec.BoundedCommand{
				Argv: process.Argv, Dir: c.FileDir(), Env: process.Env, Stdin: process.Stdin,
				MaxStdout: process.MaxStdout, StderrTail: process.StderrTail,
			})
			return tracker.ProcessResult(result), err
		},
	})
}

// openTracker returns the client of the configured provider. It contacts nothing.
func openTracker(c *config.Config, redactor *tracker.Redactor) (*tracker.Client, error) {
	open, ok := trackerAdapters[c.Tracker.Provider]
	if !ok {
		return nil, tracker.Errorf(tracker.KindInvalid, "tracker.provider %s is not implemented yet", c.Tracker.Provider)
	}
	// The key is part of every request, and the message must not repeat it.
	if !redactor.AllowsKey(c.Tracker.ProjectKey) {
		return nil, tracker.Errorf(tracker.KindInvalid, "tracker.project_key holds a known secret value and is not sent")
	}
	adapter, err := open(c)
	if err != nil {
		return nil, err
	}
	return tracker.NewClient(adapter, redactor, c.Tracker.OperationTimeout()), nil
}

// newTrackerRedactor returns the redactor for secrets and the notes the user should see.
func newTrackerRedactor(secrets *trackerSecrets, roots []string) (*tracker.Redactor, []string) {
	redactor := tracker.NewRedactor(secrets.values, tracker.LocalPaths(roots...), secrets.problem != "")
	var notes []string
	if secrets.problem != "" {
		notes = append(notes, "excerpts are withheld: "+secrets.problem)
	}
	return redactor, append(notes, redactor.Warnings()...)
}

// trackerReport holds the rendered items of one run, one per distinct problem. Items from limit
// on are over tracker.limits.max_items_per_run and are not sent.
type trackerReport struct {
	config   *config.Config
	redactor *tracker.Redactor
	notes    []string
	items    []tracker.Item
	limit    int
}

// prepareTrackerReport renders and redacts problems. It contacts nothing.
func prepareTrackerReport(c *config.Config, options tracker.Options, secrets *trackerSecrets, roots []string, problems []tracker.Problem) *trackerReport {
	options.ProjectKey = c.Tracker.ProjectKey
	options.Version = config.Version
	options.Labels = c.Tracker.Labels
	redactor, notes := newTrackerRedactor(secrets, roots)
	report := &trackerReport{config: c, redactor: redactor, notes: notes, limit: c.Tracker.MaxItemsPerRun()}
	renderer := tracker.NewRenderer(options, redactor)
	seen := map[string]bool{}
	for _, problem := range problems {
		item := renderer.Render(problem)
		if !seen[item.Fingerprint] {
			seen[item.Fingerprint] = true
			report.items = append(report.items, item)
		}
	}
	return report
}

// send reports the items to the tracker and returns one result per item, in order. A failure is
// a result, never an error, so it cannot change the verdict of the command that reports. Every
// string in a result is redacted.
func (r *trackerReport) send(ctx context.Context) ([]tracker.Result, tracker.CheckResult) {
	limit := min(r.limit, len(r.items))
	var results []tracker.Result
	var check tracker.CheckResult
	client, err := openTracker(r.config, r.redactor)
	if err != nil {
		failure, ok := errors.AsType[*tracker.Error](err)
		if !ok {
			failure = tracker.Errorf(tracker.KindInvalid, "the tracker settings cannot be used")
		}
		for range limit {
			results = append(results, tracker.Result{Outcome: tracker.OutcomeError, Err: failure})
		}
	} else {
		policy := tracker.Policy{
			Silent: r.config.Tracker.OnOpenPolicy() == config.TrackerOnOpenSilent,
			Reopen: r.config.Tracker.OnClosedPolicy() == config.TrackerOnClosedReopen,
		}
		results, check = tracker.Send(ctx, client, policy, r.config.Tracker.ProjectKey, r.items[:limit])
	}
	for range r.items[limit:] {
		results = append(results, tracker.Result{Outcome: trackerResultLimit})
	}
	return results, check
}
