package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// --report of dva ci. The run is over when the report starts, and nothing here returns an
// error: no tracker outcome can change the verdict, the exit code or the receipt status.

const trackerEventDisabled = "event disabled in dva.yml"

// trackerReportLogLimit bounds the run log read for an excerpt.
const trackerReportLogLimit = 16 << 20

// recordTracker adds the outcome to the receipt. Tests replace it.
var recordTracker = func(id string, record cirun.TrackerRecord) error {
	return cirun.RecordTracker("", id, record)
}

// checkCIReportFlags refuses --report on a route that runs no profile here. An asynchronous
// queue request ends before its run does.
func checkCIReportFlags(cmd *cobra.Command) error {
	if !cmd.Flags().Changed("report") {
		return nil
	}
	if err := checkReportMode(cmd, ciReport); err != nil {
		return err
	}
	for _, name := range []string{"budget", "list", "plan", "static-only", "lookup", "dry-run"} {
		if cmd.Flags().Changed(name) || cmd.InheritedFlags().Changed(name) {
			return fmt.Errorf("--report applies to a CI run and cannot be combined with --%s", name)
		}
	}
	if ciQueue && !cmd.Flags().Changed("wait") {
		return errors.New("--report needs the run to end here: use --queue with --wait")
	}
	return nil
}

// ciReporter reports the failures of one run.
type ciReporter struct {
	preview bool
	owner   *config.Config
	roots   []string
	skip    string // why the config reports nothing for this run
	invalid error  // why the tracker block cannot be used
	secrets func() *trackerSecrets
	before  *trackerSecrets
}

// newCIReporter decides from the config whether a run of profile can be reported, and only then
// reads the secret values. It reads them before the run too, since a step can change an env
// file. env is what the run gives its steps.
func newCIReporter(mode string, owner, root *config.Config, subproject, profile string, env []string) *ciReporter {
	r := &ciReporter{preview: mode == reportPreview, owner: owner, roots: []string{owner.FileDir(), root.FileDir()}}
	r.skip, r.invalid = trackerCIGate(owner, profile)
	if r.skip != "" || r.invalid != nil {
		return r
	}
	r.secrets = func() *trackerSecrets {
		configs, problem := trackerRunConfigs(owner, root, subproject)
		secrets := collectTrackerSecrets(configs...)
		for _, entry := range env {
			name, value, _ := strings.Cut(entry, "=")
			secrets.addVar(name, value)
		}
		if problem != "" {
			secrets.problem = problem
		}
		return secrets
	}
	r.before = r.secrets()
	return r
}

// trackerCIGate returns why the config reports nothing for a run of profile, or why its tracker
// block cannot be used.
func trackerCIGate(c *config.Config, profile string) (skip string, err error) {
	if err := trackerConfigured(c); err != nil {
		return "", err
	}
	event := c.Tracker.CIFailureEvent()
	if !enabled(event.Enabled) {
		return trackerEventDisabled, nil
	}
	if !slices.Contains(event.Profiles, profile) {
		return "profile not listed in tracker events", nil
	}
	return "", nil
}

// trackerRunConfigs returns the configs whose values a run of owner can print, and why that list
// is incomplete.
func trackerRunConfigs(owner, root *config.Config, subproject string) (configs []*config.Config, problem string) {
	configs = []*config.Config{owner}
	if owner != root {
		// The root's values can reach a child's run through the process environment.
		configs = append(configs, root)
	}
	if subproject != "" {
		// The run's steps may load the child's own environment.
		child, err := ciOwner(owner, subproject)
		if err != nil || child == nil {
			return configs, "the subproject of this run could not be loaded"
		}
		configs = append(configs, child)
	}
	return configs, ""
}

// currentSecrets returns the values read before the run together with the values now.
func (r *ciReporter) currentSecrets() *trackerSecrets {
	secrets := r.secrets()
	secrets.add(r.before.values...)
	if secrets.problem == "" {
		secrets.problem = r.before.problem
	}
	slices.Sort(secrets.values)
	secrets.values = slices.Compact(secrets.values)
	return secrets
}

// report sends the failures of a finished run, adds the outcome to run and to its receipt, and
// writes a summary on stderr. interrupted says that a signal ended the command's run. A nil
// reporter, for a command without --report, does nothing.
func (r *ciReporter) report(cmd *cobra.Command, run *cirun.Report, interrupted bool) {
	// A busy report carries the ID of the run that holds the lock.
	if r == nil || run.ID == "" || run.Status == "busy" || run.FinishedAt.IsZero() {
		return
	}
	out := &trackerSummary{w: cmd.ErrOrStderr()}
	skip := func(reason string) {
		out.line("%s", reason)
		run.Tracker = &cirun.TrackerRecord{Skipped: reason}
	}
	if r.skip != "" {
		skip(r.skip)
		return
	}
	if r.invalid != nil {
		run.Tracker = trackerInvalidRecord(r.invalid, out)
		return
	}
	problems := trackerCIProblems(*run)
	if len(problems) == 0 {
		if run.Status == "failed" {
			skip("the run failed without a failed step")
		}
		return
	}
	if interrupted {
		skip("interrupted, so nothing was reported")
		return
	}
	// A joined run carries the ID and the receipt of the run that it waited for. That run reports
	// only if it was started with --report.
	if run.SharedRun != "" || run.Queue != nil && run.Queue.Role == "joined" {
		skip("this verdict was received from another run, so nothing is reported here")
		return
	}

	options := trackerCIOptions(r.owner.Tracker.CIFailureEvent(), run.ID, problems, out.line)
	batch := prepareTrackerReport(r.owner, options, r.currentSecrets(), append(slices.Clone(r.roots), run.Root), problems)
	record := trackerRecord(batch, sendTrackerBatch(cmd, batch, r.preview, out), out)
	run.Tracker = &record
	// The receipt keeps what was sent, so a preview does not replace or add to it.
	if r.preview {
		return
	}
	if err := recordTracker(run.ID, record); err != nil {
		out.line("warning: the outcome was not recorded in the receipt: %v", err)
	}
}

// sendTrackerBatch writes the notes of the batch and returns one result per item. A preview
// prints the items and contacts nothing.
func sendTrackerBatch(cmd *cobra.Command, batch *trackerReport, preview bool, out *trackerSummary) []tracker.Result {
	for _, note := range batch.notes {
		out.line("%s", note)
	}
	if preview {
		return previewTrackerResults(batch, out)
	}
	// The command's own context may be over, and its deadline does not cover the report.
	ctx, stop := signal.NotifyContext(compareContext(cmd), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	results, check := batch.send(ctx)
	for _, warning := range check.Warnings {
		out.line("warning: %s", warning)
	}
	return results
}

// previewTrackerResults prints what would be sent. It contacts nothing.
func previewTrackerResults(batch *trackerReport, out *trackerSummary) []tracker.Result {
	results := make([]tracker.Result, len(batch.items))
	for i, item := range batch.items {
		results[i] = tracker.Result{Outcome: trackerResultPreview}
		if i >= batch.limit {
			results[i].Outcome = trackerResultLimit
		}
		_, _ = fmt.Fprintf(out.w, "\nitem %d/%d: %s\nfingerprint: %s\ntitle: %s\nlabels: %s\nbody:\n%s\n",
			i+1, len(batch.items), results[i].Outcome, item.Fingerprint, item.Title, strings.Join(item.Labels, ", "), item.Body)
	}
	return results
}

// trackerRecord summarizes the results, one per item, and returns what the receipt keeps.
func trackerRecord(batch *trackerReport, results []tracker.Result, out *trackerSummary) cirun.TrackerRecord {
	var record cirun.TrackerRecord
	for i, result := range results {
		item := batch.items[i]
		record.Items = append(record.Items, cirun.TrackerItem{
			Fingerprint: item.Fingerprint, Subject: item.Subject,
			Outcome: string(result.Outcome), ID: result.ID, URL: result.URL,
		})
		for _, warning := range result.Warnings {
			out.line("warning: %s", warning)
		}
		if result.Err != nil {
			out.line("error: %s", result.Err.Error())
			kind := string(result.Err.Kind)
			record.Errors = append(record.Errors, cirun.TrackerError{
				Fingerprint: item.Fingerprint, Kind: kind,
				Message: strings.TrimPrefix(result.Err.Error(), kind+": "),
			})
			continue
		}
		text := strings.Join(strings.Fields(string(result.Outcome)+" "+result.ID+" "+result.URL), " ")
		if item.Subject != "" {
			text += " (" + item.Subject + ")"
		}
		out.line("%s", text)
	}
	return record
}

// trackerSummary writes the "tracker:" lines, each distinct one once: items often fail alike.
type trackerSummary struct {
	w       io.Writer
	written map[string]bool
}

func (s *trackerSummary) line(format string, args ...any) {
	line := "tracker: " + fmt.Sprintf(format, args...)
	if s.written[line] {
		return
	}
	if s.written == nil {
		s.written = map[string]bool{}
	}
	s.written[line] = true
	_, _ = fmt.Fprintln(s.w, line)
}

// noteReportNotQueued says that a queued request does not carry --report.
func noteReportNotQueued(cmd *cobra.Command) {
	if cmd.Flags().Changed("report") {
		(&trackerSummary{w: cmd.ErrOrStderr()}).line("the wait ended before the run, and a queued request does not report")
	}
}
