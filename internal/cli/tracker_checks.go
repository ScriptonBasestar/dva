package cli

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// --report of dva validate and dva doctor. The command has its verdict before the report starts,
// and nothing here returns an error: no tracker outcome can change the exit code.

// checkReportArgs checks --report of a command that takes no argument. The value of the flag is
// written with "=", so "--report preview" would send: with --report, arguments are refused.
func checkReportArgs(cmd *cobra.Command, mode string, args []string) error {
	if !cmd.Flags().Changed("report") {
		return nil
	}
	if err := checkReportMode(cmd, mode); err != nil {
		return err
	}
	if len(args) > 0 {
		return errors.New("--report takes no argument: write --report or --report=preview")
	}
	return nil
}

// noteUnreportable says that --report had no config to report with.
func noteUnreportable(cmd *cobra.Command) {
	(&trackerSummary{w: cmd.ErrOrStderr()}).line("nothing was reported: dva.yml could not be loaded")
}

// trackerValidateProblems turns the findings of dva validate into problems. The caller passes
// warnings only when events.validate.include_warnings asks for them.
func trackerValidateProblems(errs []validateError, warnings []validateWarning) []tracker.Problem {
	now := time.Now()
	var problems []tracker.Problem
	for _, found := range errs {
		problems = append(problems, tracker.Problem{
			Source: tracker.SourceValidate, Status: "error",
			SchemaPath: found.Path, Message: found.Message, OccurredAt: now,
		})
	}
	for _, warning := range warnings {
		problems = append(problems, tracker.Problem{
			Source: tracker.SourceValidate, Status: "warning",
			Category: warning.Category, Message: warning.Message, OccurredAt: now,
		})
	}
	return problems
}

// trackerDoctorProblems turns the checks that did not pass into problems. A check that --fix
// repaired has passed.
func trackerDoctorProblems(results []DoctorResult) []tracker.Problem {
	now := time.Now()
	var problems []tracker.Problem
	for _, result := range results {
		if !result.Passed {
			problems = append(problems, tracker.Problem{
				Source: tracker.SourceDoctor, Status: "failed",
				Check: result.Name, Message: result.Finding, OccurredAt: now,
			})
		}
	}
	return problems
}

// trackerTreeSecrets reads the values of c and of every subproject it declares, since validate
// and doctor inspect them all.
func trackerTreeSecrets(c *config.Config) *trackerSecrets {
	configs := []*config.Config{c}
	problem := ""
	for _, name := range slices.Sorted(maps.Keys(c.Subprojects)) {
		child, err := ciOwner(c, name)
		if err != nil || child == nil {
			problem = "a subproject could not be loaded"
			continue
		}
		configs = append(configs, child)
	}
	secrets := collectTrackerSecrets(configs...)
	if problem != "" {
		secrets.problem = problem
	}
	return secrets
}

// reportValidateProblems reports the findings of dva validate and returns what the --json
// document says about it, nil when there was nothing to say.
func reportValidateProblems(cmd *cobra.Command, c *config.Config, mode string, errs []validateError, warnings []validateWarning) *cirun.TrackerRecord {
	event := c.Tracker.ValidateEvent()
	if !enabled(event.IncludeWarnings) {
		warnings = nil
	}
	return reportCheckProblems(cmd, c, mode, event.Enabled, event.IncludeMessage,
		trackerValidateProblems(errs, warnings))
}

// reportDoctorProblems is reportValidateProblems for dva doctor.
func reportDoctorProblems(cmd *cobra.Command, c *config.Config, mode string, results []DoctorResult) *cirun.TrackerRecord {
	event := c.Tracker.DoctorEvent()
	return reportCheckProblems(cmd, c, mode, event.Enabled, event.IncludeMessage, trackerDoctorProblems(results))
}

func reportCheckProblems(cmd *cobra.Command, c *config.Config, mode string, on, includeMessage *bool, problems []tracker.Problem) *cirun.TrackerRecord {
	out := &trackerSummary{w: cmd.ErrOrStderr()}
	if err := trackerConfigured(c); err != nil {
		return trackerInvalidRecord(err, out)
	}
	if !enabled(on) {
		out.line("%s", trackerEventDisabled)
		return &cirun.TrackerRecord{Skipped: trackerEventDisabled}
	}
	if len(problems) == 0 {
		return nil
	}
	batch := prepareTrackerReport(c, tracker.Options{IncludeMessage: enabled(includeMessage)},
		trackerTreeSecrets(c), []string{c.FileDir()}, problems)
	// A name that holds a secret or a path is emptied, so distinct checks can end up alike.
	if merged := len(problems) - len(batch.items); merged > 0 {
		out.line("%s", fmt.Sprintf("%d problem(s) share the fingerprint of another and are reported with it", merged))
	}
	record := trackerRecord(batch, sendTrackerBatch(cmd, batch, mode == reportPreview, out), out)
	return &record
}

// trackerInvalidRecord reports a tracker block that is absent or invalid.
func trackerInvalidRecord(err error, out *trackerSummary) *cirun.TrackerRecord {
	message := strings.ReplaceAll(err.Error(), "\n", "; ")
	out.line("error: %s: %s", tracker.KindInvalid, message)
	return &cirun.TrackerRecord{Errors: []cirun.TrackerError{{Kind: string(tracker.KindInvalid), Message: message}}}
}
