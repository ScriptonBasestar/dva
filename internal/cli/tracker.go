package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

const (
	trackerPreviewNotice = "redaction uses current values"
	trackerResultPreview = "preview"
	trackerResultLimit   = "skipped: limit"
)

// The run store has no override for its directory, so tests replace the readers.
var (
	readTrackerRun = func(ctx context.Context, id string) (cirun.Report, error) { return cirun.ReadRun(ctx, "", id) }
	readTrackerLog = func(id string) ([]byte, error) { return cirun.ReadStoredLog("", id) }
)

var trackerCmd = &cobra.Command{
	Use:   "tracker",
	Short: "Show what DVA would report to an issue tracker",
	Long: `Work with the tracker: block of dva.yml.

  dva tracker preview ci <run-id>   the items a recorded failed run would report
  dva tracker preview validate      the items the current validation problems would report
  dva tracker preview doctor        the items the current failing doctor checks would report

Sending is not implemented yet: no command contacts a tracker.`,
}

var trackerPreviewCmd = &cobra.Command{
	Use:   "preview",
	Short: "Render tracker items without sending them",
	Long: `Render the title, labels and body of each item after redaction and size limits. No tracker is
contacted and no token is needed.

The list of secret values comes from the current config and environment, which the first line
says. A value that only the original run had is not known here. When an environment input cannot
be read, every excerpt is withheld. Items over tracker.limits.max_items_per_run are shown as
"skipped: limit".`,
}

var trackerPreviewCICmd = &cobra.Command{
	Use:   "ci <run-id>",
	Short: "Preview the items of a recorded failed CI run",
	Long: `Read a CI receipt of this machine and render one item per failed step. A run stopped by its
deadline gives one item for the profile. The run ID may be shortened to 8 characters.
A run of a declared subproject (dva ci --project) uses the subproject's own tracker block.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := loadConfig(config.ForCI())
		if err != nil {
			return err
		}
		return previewTrackerCI(cmd, c, args[0])
	},
}

var trackerPreviewValidateCmd = &cobra.Command{
	Use:   "validate",
	Short: "Preview the items of the current validation problems",
	Long: `Run the checks of dva validate and render one item per error. Warnings are included when
tracker.events.validate.include_warnings is true.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return previewTrackerValidate(cmd, loadConfigForValidate())
	},
}

var trackerPreviewDoctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Preview the items of the current failing doctor checks",
	Long: `Run the checks of dva doctor and render one item per failing check. Tunnel checks are left out
because they can use the network. The docker check and the commands declared under checks: run as
they do in dva doctor, so a declared command that uses the network still does.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return previewTrackerDoctor(cmd, mustLoadConfig())
	},
}

func init() {
	trackerCmd.GroupID = "project"
	registerCommands(trackerPreviewCmd, outputTextDoc, trackerPreviewCICmd, trackerPreviewValidateCmd, trackerPreviewDoctorCmd)
	setGroupParentBehavior(trackerPreviewCmd)
	registerCommands(trackerCmd, outputGroup, trackerPreviewCmd)
	setGroupParentBehavior(trackerCmd)
	registerCommands(rootCmd, outputGroup, trackerCmd)
}

type trackerPreviewItem struct {
	Result      string   `json:"result"`
	Source      string   `json:"source"`
	Scope       string   `json:"scope"`
	Subject     string   `json:"subject"`
	Status      string   `json:"status"`
	ExitCode    *int     `json:"exit_code"`
	Fingerprint string   `json:"fingerprint"`
	Label       string   `json:"label"`
	Labels      []string `json:"labels"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
}

type trackerPreviewReport struct {
	Redaction string               `json:"redaction"`
	Notes     []string             `json:"notes"`
	Items     []trackerPreviewItem `json:"items"`
}

func (r *trackerPreviewReport) note(format string, args ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, args...))
}

func newTrackerPreview() *trackerPreviewReport {
	return &trackerPreviewReport{Redaction: trackerPreviewNotice, Notes: []string{}, Items: []trackerPreviewItem{}}
}

// trackerConfigured refuses a config whose tracker block is absent or invalid: a preview of
// settings that sending would reject says nothing.
func trackerConfigured(c *config.Config) error {
	if c.Tracker == nil {
		return errors.New("tracker not configured: dva.yml has no tracker block")
	}
	return errors.Join(c.ValidateTracker()...)
}

// trackerSecrets collects the values that must not leave the host. problem says why the list is
// incomplete. It never holds a value.
type trackerSecrets struct {
	values  []string
	problem string
}

var sensitiveEnvName = regexp.MustCompile(`TOKEN|SECRET|PASSWORD|KEY`)

func (s *trackerSecrets) addVar(name, value string) {
	if value != "" && sensitiveEnvName.MatchString(strings.ToUpper(name)) {
		s.values = append(s.values, value)
	}
}

// addConfig adds what c itself passes to a child: its env inputs, its declared variables and the
// environment of its CI steps.
func (s *trackerSecrets) addConfig(c *config.Config) {
	load := newOwnedConfigEnvironment(c)
	for name, value := range load.env.Vars {
		s.addVar(name, value)
	}
	for _, name := range c.Tracker.SecretEnvNames() {
		s.values = append(s.values, load.env.Vars[name], os.Getenv(name))
	}
	s.values = append(s.values, c.SopsEnvValues(load.report, load.env)...)
	if c.CI != nil {
		for _, profile := range c.CI.Profiles {
			for _, step := range profile.Steps {
				for name, value := range step.Environment {
					s.addVar(name, value)
				}
				if step.OCI != nil {
					for name, value := range step.OCI.Environment {
						s.addVar(name, value)
					}
				}
			}
		}
	}
	if load.report.Incomplete() || len(c.UnsealedEnvTargets(load.report)) > 0 {
		s.problem = "an environment input could not be read"
	}
}

func collectTrackerSecrets(configs ...*config.Config) *trackerSecrets {
	s := &trackerSecrets{}
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		s.addVar(name, value)
	}
	for _, c := range configs {
		s.addConfig(c)
	}
	s.values = slices.DeleteFunc(s.values, func(v string) bool { return v == "" })
	return s
}

// render fills the report with one item per distinct problem.
func (r *trackerPreviewReport) render(c *config.Config, options tracker.Options, secrets *trackerSecrets, roots []string, problems []tracker.Problem) {
	options.ProjectKey = c.Tracker.ProjectKey
	options.Version = config.Version
	options.Labels = c.Tracker.Labels
	redactor := tracker.NewRedactor(secrets.values, tracker.LocalPaths(roots...), secrets.problem != "")
	if secrets.problem != "" {
		r.note("excerpts are withheld: %s", secrets.problem)
	}
	for _, warning := range redactor.Warnings() {
		r.note("%s", warning)
	}
	renderer := tracker.NewRenderer(options, redactor)
	seen := map[string]bool{}
	for _, problem := range problems {
		item := renderer.Render(problem)
		if seen[item.Fingerprint] {
			continue
		}
		seen[item.Fingerprint] = true
		result := trackerResultPreview
		if len(r.Items) >= c.Tracker.MaxItemsPerRun() {
			result = trackerResultLimit
		}
		r.Items = append(r.Items, trackerPreviewItem{
			Result: result, Source: string(item.Source), Scope: item.Scope, Subject: item.Subject,
			Status: item.Status, ExitCode: item.ExitCode, Fingerprint: item.Fingerprint,
			Label: item.Label, Labels: item.Labels, Title: item.Title, Body: item.Body,
		})
	}
}

func (r *trackerPreviewReport) write(cmd *cobra.Command) error {
	if jsonOutput {
		return writeResult(cmd, r)
	}
	var b strings.Builder
	b.WriteString(r.Redaction + "\n")
	for _, note := range r.Notes {
		b.WriteString("note: " + note + "\n")
	}
	if len(r.Items) == 0 {
		b.WriteString("nothing to report\n")
	}
	for i, item := range r.Items {
		fmt.Fprintf(&b, "\nitem %d/%d: %s\ntitle: %s\nlabels: %s\nbody:\n%s\n",
			i+1, len(r.Items), item.Result, item.Title, strings.Join(item.Labels, ", "), item.Body)
	}
	_, err := io.WriteString(cmd.OutOrStdout(), b.String())
	return err
}

func enabled(flag *bool) bool { return flag != nil && *flag }

func (r *trackerPreviewReport) noteDisabled(event string, flag *bool) {
	if !enabled(flag) {
		r.note("tracker.events.%s is not enabled", event)
	}
}

func previewTrackerCI(cmd *cobra.Command, root *config.Config, id string) error {
	run, err := readTrackerRun(compareContext(cmd), id)
	if err != nil {
		return err
	}
	c, known, err := trackerRunOwner(root, run.Root)
	if err != nil {
		return err
	}
	if err := trackerConfigured(c); err != nil {
		return err
	}
	event := c.Tracker.CIFailureEvent()
	report := newTrackerPreview()
	report.noteDisabled("ci_failure", event.Enabled)
	if enabled(event.Enabled) && !slices.Contains(event.Profiles, run.Profile) {
		report.note("the profile of this run is not listed in tracker.events.ci_failure.profiles")
	}

	configs := []*config.Config{c}
	unreadable := ""
	if !known {
		unreadable = "the run was recorded in another checkout, whose environment is not known here"
	}
	if run.Subproject != "" {
		// The run's steps may load the child's own environment.
		if child, err := ciOwner(c, run.Subproject); err != nil || child == nil {
			unreadable = "the subproject of this run could not be loaded"
		} else {
			configs = append(configs, child)
		}
	}
	secrets := collectTrackerSecrets(configs...)
	if unreadable != "" {
		secrets.problem = unreadable
	}

	problems := trackerCIProblems(run)
	if run.Status == "failed" && len(problems) == 0 {
		report.note("the run failed without a failed step")
	}
	lines := event.MaxLogLines()
	if lines > 0 && len(problems) > 0 {
		log, err := readTrackerLog(run.ID)
		if err != nil {
			// The error can name a local path.
			report.note("the run log could not be read, so there is no log excerpt")
		}
		for i := range problems {
			problems[i].Log = string(log)
		}
	}
	for i := range problems {
		problems[i].Labels = event.Labels
	}
	report.render(c, tracker.Options{IncludeMessage: enabled(event.IncludeMessage), LogLines: lines},
		secrets, []string{c.FileDir(), root.FileDir(), run.Root}, problems)
	return report.write(cmd)
}

// trackerRunOwner returns the config a run belongs to: this root, or the declared subproject
// that dva ci --project ran. known is false for a run of any other checkout.
func trackerRunOwner(c *config.Config, runRoot string) (owner *config.Config, known bool, err error) {
	if sameDirectory(c.FileDir(), runRoot) {
		return c, true, nil
	}
	for _, name := range slices.Sorted(maps.Keys(c.Subprojects)) {
		dir := c.Subprojects[name].Path
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(c.FileDir(), dir)
		}
		if sameDirectory(dir, runRoot) {
			owner, err = ciOwner(c, name)
			if err == nil && owner == nil {
				err = fmt.Errorf("subproject %q could not be loaded", name)
			}
			return owner, true, err
		}
	}
	return c, false, nil
}

func sameDirectory(a, b string) bool {
	resolve := func(path string) string {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		return filepath.Clean(path)
	}
	return a != "" && b != "" && resolve(a) == resolve(b)
}

// trackerCIProblems maps a receipt to problems: one per failed step, or one for the profile when
// its deadline stopped the run. The steps that the deadline cut off are part of that one.
func trackerCIProblems(run cirun.Report) []tracker.Problem {
	if run.Status != "failed" && run.Status != "timed_out" {
		return nil
	}
	problem := func(step, status, message string, at time.Time) tracker.Problem {
		if at.IsZero() {
			at = run.FinishedAt
		}
		p := tracker.Problem{
			Source: tracker.SourceCI, Status: status, Profile: run.Profile, Subproject: run.Subproject,
			Step: step, Message: message, RunID: run.ID, OccurredAt: at,
		}
		if run.Attestation.Available {
			p.Commit, p.Dirty = run.Attestation.Commit, run.Attestation.Dirty
		}
		return p
	}
	var problems []tracker.Problem
	if run.Status == "timed_out" {
		problems = append(problems, problem("", run.Status, run.Error, run.FinishedAt))
	}
	for _, step := range run.Steps {
		if step.Status == "failed" || step.Status == "timed_out" && run.Status != "timed_out" {
			problems = append(problems, problem(step.Name, step.Status, step.Error, step.FinishedAt))
		}
	}
	return problems
}

func previewTrackerValidate(cmd *cobra.Command, c *config.Config) error {
	if err := trackerConfigured(c); err != nil {
		return err
	}
	event := c.Tracker.ValidateEvent()
	report := newTrackerPreview()
	report.noteDisabled("validate", event.Enabled)

	now := time.Now()
	var problems []tracker.Problem
	for _, problem := range trackerValidateErrors(c) {
		problems = append(problems, tracker.Problem{
			Source: tracker.SourceValidate, Status: "error",
			SchemaPath: problem.Path, Message: problem.Message, OccurredAt: now,
		})
	}
	if enabled(event.IncludeWarnings) {
		for _, warning := range trackerValidateWarnings(c) {
			problems = append(problems, tracker.Problem{
				Source: tracker.SourceValidate, Status: "warning",
				Category: warning.Category, Message: warning.Message, OccurredAt: now,
			})
		}
	}
	report.render(c, tracker.Options{IncludeMessage: enabled(event.IncludeMessage)},
		collectTrackerSecrets(c), []string{c.FileDir()}, problems)
	return report.write(cmd)
}

// trackerValidateErrors runs the hard checks of dva validate.
func trackerValidateErrors(c *config.Config) []validateError {
	var hard []error
	for _, problem := range c.LoadProblems() {
		hard = append(hard, errors.New(problem))
	}
	if err := c.Validate(); err != nil {
		hard = append(hard, err)
	}
	if err := checkEnvBridgeOriginAndVersion(c); err != nil {
		hard = append(hard, err)
	}
	if problems := detectUnrunnableComposeCommands(c); len(problems) > 0 {
		hard = append(hard, fmt.Errorf("%d compose runner command(s) contain no command word", len(problems)))
	}
	var out []validateError
	for _, err := range dedupeErrors(hard) {
		out = append(out, parseValidateErrors(err)...)
	}
	return out
}

// trackerValidateWarnings runs the warning checks that dva validate runs by default, under the
// same categories.
func trackerValidateWarnings(c *config.Config) []validateWarning {
	report := newValidateReport(c)
	for _, warning := range c.ValidateComposeProjectNames() {
		report.addComposeNameWarning(warning)
	}
	for _, diagnostic := range c.ValidateDiagnostics() {
		report.add("semantic", diagnostic.Message)
	}
	report.add("interaction_collision", detectInteractionCollisionWarnings(c)...)

	suppressed := &suppressionSummary{}
	drift, driftSuppressed := detectConfigDriftWarningsWithSuppressions(c)
	suppressed.merge(driftSuppressed)
	report.add("config_drift", drift...)
	suggestions, suggestionSuppressed := detectConfigSuggestionWarningsWithSuppressions(c)
	suppressed.merge(suggestionSuppressed)
	report.add("config_suggestion", suggestions...)
	report.add("ci_entrypoint", detectCIEntrypointWarnings(c)...)
	report.add("ignore_stale", suppressed.stale...)
	report.add("ignore_redundant", suppressed.redundant...)
	report.add("ignore_overbroad", suppressed.overbroad...)

	if len(c.Devcontainer) > 0 && isDevcontainerEnabled(c.Devcontainer) &&
		!fileExists(filepath.Join(c.FileDir(), ".devcontainer", "devcontainer.json")) {
		report.add("devcontainer", "devcontainer section found but .devcontainer/devcontainer.json missing\n  → run: dva config validate --fix")
	}
	return report.Warnings
}

func previewTrackerDoctor(cmd *cobra.Command, c *config.Config) error {
	if err := trackerConfigured(c); err != nil {
		return err
	}
	event := c.Tracker.DoctorEvent()
	report := newTrackerPreview()
	report.noteDisabled("doctor", event.Enabled)

	offline, skipped := withoutTunnels(c)
	if skipped {
		report.note("tunnel checks are left out: they can use the network")
	}
	now := time.Now()
	var problems []tracker.Problem
	for _, result := range runDoctorChecks(offline) {
		if !result.Passed {
			problems = append(problems, tracker.Problem{
				Source: tracker.SourceDoctor, Status: "failed",
				Check: result.Name, Message: result.Finding, OccurredAt: now,
			})
		}
	}
	report.render(c, tracker.Options{IncludeMessage: enabled(event.IncludeMessage)},
		collectTrackerSecrets(c), []string{c.FileDir()}, problems)
	return report.write(cmd)
}

// withoutTunnels returns a copy of c whose stack entries declare no tunnel.
func withoutTunnels(c *config.Config) (*config.Config, bool) {
	clone := *c
	clone.Stack = maps.Clone(c.Stack)
	skipped := false
	for name, entry := range c.Stack {
		if entry == nil || entry.Tunnel == nil {
			continue
		}
		copied := *entry
		copied.Tunnel = nil
		clone.Stack[name] = &copied
		skipped = true
	}
	return &clone, skipped
}
