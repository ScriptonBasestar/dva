package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// Reading the state of linked items: `dva tracker status` and `dva ci status --with-tracker`.
// Both write nothing to the tracker and nothing to a receipt.

// The states of a linked item beside the tracker's open and closed.
const trackerStateNotFound = "not_found"

var trackerFingerprintFormat = regexp.MustCompile(`^v1-[0-9a-f]{24}$`)

// listCIReports returns the receipts of the roots, or of the host without one. Tests replace it:
// the receipt store of a host cannot be moved.
var listCIReports = func(roots []string) ([]cirun.Report, error) {
	result, err := cirun.StatusForRoots("", roots, nil)
	return result.Reports, err
}

var (
	trackerStatusRun         string
	trackerStatusFingerprint string
)

var trackerStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show whether the items linked to CI failures are open or closed",
	Long: `Ask the tracker about the items of reported CI failures. Nothing is created or changed.

Without a flag, the items recorded in the receipts of this checkout and its declared subprojects,
newest first, up to tracker.limits.max_items_per_run. With --run, the items of one run. A run
that recorded none is looked up by the fingerprints of its failed steps, so an item that another
machine filed is found too. With --fingerprint, one problem.

An item is read by its recorded id, and found by its fingerprint when there is no id or the
tracker no longer has it. The exit status is not 0 when a tracker block is missing or invalid, or
when a lookup fails. The other items are still shown.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) (err error) {
		c, err := loadConfig(config.ForCI())
		if err != nil {
			return err
		}
		if cmd.Flags().Changed("run") && cmd.Flags().Changed("fingerprint") {
			return errors.New("--run and --fingerprint cannot be combined")
		}
		if cmd.Flags().Changed("fingerprint") && !trackerFingerprintFormat.MatchString(trackerStatusFingerprint) {
			return errors.New("--fingerprint takes the value that dva-fingerprint: shows, v1- and 24 hex digits")
		}
		if cmd.Flags().Changed("run") && trackerStatusRun == "" {
			return errors.New("--run requires a run ID")
		}
		ctx, finish, err := lifecycleCommandContext(cmd, nil)
		if err != nil {
			return err
		}
		defer finish(&err)
		ctx, cancel := context.WithTimeout(ctx, tracker.RunLimit)
		defer cancel()
		return showTrackerStatus(ctx, cmd, c, trackerStatusRun, trackerStatusFingerprint)
	},
}

func init() {
	trackerStatusCmd.Flags().StringVar(&trackerStatusRun, "run", "", "Show the items of this CI run (8 to 32 characters of its ID)")
	trackerStatusCmd.Flags().StringVar(&trackerStatusFingerprint, "fingerprint", "", "Show the item of this problem fingerprint")
	registerCommands(trackerCmd, outputTextDoc, trackerStatusCmd)
}

// trackerLink is what is known here about one reported problem.
type trackerLink struct {
	root       string // the config directory that owns the tracker block
	subproject string
	item       cirun.TrackerItem
	runID      string
}

// trackerLookup reads items with the tracker block of one config.
type trackerLookup struct {
	client     *tracker.Client
	projectKey string
	hasStatus  bool
	failure    *tracker.Error // why every lookup fails
	notes      []string
}

// newTrackerLookup checks the tracker once. A failure is kept for each lookup to report. also
// holds other configs whose values could show up in what the tracker command prints.
func newTrackerLookup(ctx context.Context, c *config.Config, subprojects []string, also ...*config.Config) *trackerLookup {
	configs := append([]*config.Config{c}, also...)
	problem := ""
	for _, name := range subprojects {
		more, why := trackerRunConfigs(c, c, name)
		configs = append(configs, more[1:]...)
		problem = cmp.Or(problem, why)
	}
	secrets := collectTrackerSecrets(configs...)
	secrets.problem = cmp.Or(problem, secrets.problem)
	redactor, notes := newTrackerRedactor(secrets, []string{c.FileDir()})
	l := &trackerLookup{projectKey: c.Tracker.ProjectKey, notes: notes}
	client, err := openTracker(c, redactor)
	if err != nil {
		l.failure = trackerFailure(err)
		return l
	}
	check, err := client.Check(ctx, l.projectKey)
	if err != nil {
		l.failure = trackerFailure(err)
		return l
	}
	l.client, l.hasStatus = client, check.HasStatus
	l.notes = append(l.notes, check.Warnings...)
	return l
}

func trackerFailure(err error) *tracker.Error {
	if failure, ok := errors.AsType[*tracker.Error](err); ok {
		return failure
	}
	return tracker.Errorf(tracker.KindInvalid, "the tracker settings cannot be used")
}

// read returns the item of a fingerprint, the one the next report would act on. id is read
// directly when the tracker can. A nil item without an error means the tracker has none.
func (l *trackerLookup) read(ctx context.Context, fingerprint, id string) (*tracker.RemoteItem, []string, *tracker.Error) {
	if l.failure != nil {
		return nil, nil, l.failure
	}
	item := tracker.Item{ProjectKey: l.projectKey, Fingerprint: fingerprint, Label: tracker.Label(fingerprint)}
	// A receipt is a local file, and its id becomes an argument of a command.
	if l.hasStatus && id != "" && !strings.HasPrefix(id, "-") {
		found, err := l.client.Status(ctx, item, id)
		if err == nil {
			return &found, trackerItemNotes(found), nil
		}
		if failure := trackerFailure(err); !failure.Missing() {
			return nil, nil, failure
		}
	}
	items, err := l.client.Find(ctx, item, "")
	if err != nil {
		return nil, nil, trackerFailure(err)
	}
	if len(items) == 0 {
		return nil, nil, nil
	}
	current, warnings := tracker.Current(items)
	return &current, append(trackerItemNotes(current), warnings...), nil
}

func trackerItemNotes(item tracker.RemoteItem) []string {
	if item.Note == "" {
		return nil
	}
	return []string{item.Note}
}

func trackerLookupError(fingerprint string, failure *tracker.Error) *cirun.TrackerError {
	kind := string(failure.Kind)
	return &cirun.TrackerError{Fingerprint: fingerprint, Kind: kind, Message: strings.TrimPrefix(failure.Error(), kind+": ")}
}

type trackerStatusItem struct {
	Fingerprint string              `json:"fingerprint"`
	Subject     string              `json:"subject,omitempty"`
	RunID       string              `json:"run_id,omitempty"`
	LastOutcome string              `json:"last_outcome,omitempty"`
	ID          string              `json:"id,omitempty"`
	URL         string              `json:"url,omitempty"`
	State       string              `json:"state,omitempty"` // open, closed or not_found; empty with an error
	Warnings    []string            `json:"warnings,omitempty"`
	Error       *cirun.TrackerError `json:"error,omitempty"`
}

type trackerStatusReport struct {
	Notes []string            `json:"notes"`
	Items []trackerStatusItem `json:"items"`
}

func (r *trackerStatusReport) note(notes ...string) {
	for _, note := range notes {
		if !slices.Contains(r.Notes, note) {
			r.Notes = append(r.Notes, note)
		}
	}
}

func showTrackerStatus(ctx context.Context, cmd *cobra.Command, c *config.Config, runID, fingerprint string) error {
	report := &trackerStatusReport{Notes: []string{}, Items: []trackerStatusItem{}}
	owners := map[string]*config.Config{c.FileDir(): c}
	var links []trackerLink
	var err error
	if runID != "" {
		links, err = trackerRunLinks(ctx, c, runID, owners, report)
	} else {
		links, err = trackerRecordedLinks(c, owners, report)
	}
	if err != nil {
		return err
	}
	if fingerprint != "" {
		links = slices.DeleteFunc(links, func(l trackerLink) bool { return l.item.Fingerprint != fingerprint })
		if len(links) == 0 {
			// Nothing here reported it. Another machine may have.
			links = []trackerLink{{root: c.FileDir(), item: cirun.TrackerItem{Fingerprint: fingerprint}}}
		}
	} else if runID == "" && len(links) == 0 {
		if err := trackerConfigured(c); err != nil {
			return err
		}
	}
	if runID == "" && fingerprint == "" && len(links) > 0 {
		if limit := cmp.Or(c.Tracker, owners[links[0].root].Tracker).MaxItemsPerRun(); len(links) > limit {
			report.note(fmt.Sprintf("%d older items are left out (tracker.limits.max_items_per_run)", len(links)-limit))
			links = links[:limit]
		}
	}

	subprojects := map[string][]string{}
	for _, link := range links {
		if link.subproject != "" && !slices.Contains(subprojects[link.root], link.subproject) {
			subprojects[link.root] = append(subprojects[link.root], link.subproject)
		}
	}
	lookups := map[string]*trackerLookup{}
	failed := 0
	for _, link := range links {
		entry := trackerStatusItem{
			Fingerprint: link.item.Fingerprint, Subject: link.item.Subject, RunID: link.runID,
			LastOutcome: link.item.Outcome, ID: link.item.ID, URL: link.item.URL,
		}
		lookup := lookups[link.root]
		if lookup == nil {
			owner := owners[link.root]
			if err := trackerConfigured(owner); err != nil {
				lookup = &trackerLookup{failure: tracker.Errorf(tracker.KindInvalid, "%s", strings.ReplaceAll(err.Error(), "\n", "; "))}
			} else {
				lookup = newTrackerLookup(ctx, owner, subprojects[link.root], c)
			}
			lookups[link.root] = lookup
			report.note(lookup.notes...)
		}
		found, warnings, failure := lookup.read(ctx, link.item.Fingerprint, link.item.ID)
		entry.Warnings = warnings
		switch {
		case failure != nil:
			entry.Error = trackerLookupError(link.item.Fingerprint, failure)
			failed++
		case found == nil:
			entry.State = trackerStateNotFound
		default:
			entry.ID, entry.URL, entry.State = found.ID, found.URL, string(found.State)
		}
		report.Items = append(report.Items, entry)
	}

	if err := report.write(cmd); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d tracker lookups failed", failed, len(report.Items))
	}
	return nil
}

// trackerRecordedLinks returns one link per owner and fingerprint from the receipts of c and of
// its declared subprojects, newest first. The id is the newest one any receipt recorded.
func trackerRecordedLinks(c *config.Config, owners map[string]*config.Config, report *trackerStatusReport) ([]trackerLink, error) {
	runs, err := listCIReports(trackerProjectDirs(c))
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(runs, func(a, b cirun.Report) int { return b.FinishedAt.Compare(a.FinishedAt) })

	var links []trackerLink
	seen := map[string]int{}
	for _, run := range runs {
		if run.Tracker == nil || len(run.Tracker.Items) == 0 {
			continue
		}
		owner, known, err := trackerRunOwner(c, run.Root)
		if err != nil || !known {
			report.note(fmt.Sprintf("the config of %q could not be read, so its items are left out", run.Root))
			continue
		}
		owners[owner.FileDir()] = owner
		for _, item := range run.Tracker.Items {
			if !trackerFingerprintFormat.MatchString(item.Fingerprint) {
				continue
			}
			key := owner.FileDir() + "\x00" + item.Fingerprint
			if i, ok := seen[key]; ok {
				if links[i].item.ID == "" {
					links[i].item.ID, links[i].item.URL = item.ID, item.URL
				}
				continue
			}
			seen[key] = len(links)
			links = append(links, trackerLink{root: owner.FileDir(), subproject: run.Subproject, item: item, runID: run.ID})
		}
	}
	return links, nil
}

// trackerProjectDirs returns the directory of c and of each declared subproject.
func trackerProjectDirs(c *config.Config) []string {
	dirs := []string{c.FileDir()}
	for _, name := range slices.Sorted(maps.Keys(c.Subprojects)) {
		dir := c.Subprojects[name].Path
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(c.FileDir(), dir)
		}
		dirs = append(dirs, dir)
	}
	return dirs
}

// trackerRunLinks returns the items one run recorded. For a run that recorded none, they are the
// fingerprints its failed steps would be reported under now.
func trackerRunLinks(ctx context.Context, c *config.Config, id string, owners map[string]*config.Config, report *trackerStatusReport) ([]trackerLink, error) {
	run, err := readTrackerRun(ctx, id)
	if err != nil {
		return nil, err
	}
	owner, known, err := trackerRunOwner(c, run.Root)
	if err != nil {
		return nil, err
	}
	if !known {
		return nil, errors.New("the run was recorded in another checkout; run this command there")
	}
	if err := trackerConfigured(owner); err != nil {
		return nil, err
	}
	owners[owner.FileDir()] = owner

	var items []cirun.TrackerItem
	if run.Tracker != nil {
		items = run.Tracker.Items
	}
	if len(items) == 0 {
		problems := trackerCIProblems(run)
		if len(problems) == 0 {
			report.note("the run recorded no item and has no failed step")
			return nil, nil
		}
		// No excerpt is needed: a fingerprint does not depend on one.
		configs, unreadable := trackerRunConfigs(owner, c, run.Subproject)
		secrets := collectTrackerSecrets(configs...)
		secrets.problem = cmp.Or(unreadable, secrets.problem)
		batch := prepareTrackerReport(owner, tracker.Options{}, secrets, []string{owner.FileDir(), c.FileDir(), run.Root}, problems)
		for _, item := range batch.items {
			items = append(items, cirun.TrackerItem{Fingerprint: item.Fingerprint, Subject: item.Subject})
		}
		report.note("the run recorded no item, so the fingerprints are computed from its failed steps")
	}
	var links []trackerLink
	for _, item := range items {
		if trackerFingerprintFormat.MatchString(item.Fingerprint) {
			links = append(links, trackerLink{root: owner.FileDir(), subproject: run.Subproject, item: item, runID: run.ID})
		}
	}
	return links, nil
}

// printable escapes what a terminal would act on. Receipts and trackers are not trusted input.
func printable(text string) string {
	var b strings.Builder
	for _, char := range text {
		if unicode.IsPrint(char) {
			b.WriteRune(char)
		} else {
			b.WriteString(strings.Trim(strconv.QuoteRune(char), "'"))
		}
	}
	return b.String()
}

func (r *trackerStatusReport) write(cmd *cobra.Command) error {
	if jsonOutput {
		return writeResult(cmd, r)
	}
	var b strings.Builder
	for _, note := range r.Notes {
		fmt.Fprintf(&b, "note: %s\n", printable(note))
	}
	if len(r.Items) == 0 {
		b.WriteString("no linked items\n")
	}
	for _, item := range r.Items {
		fields := []string{cmp.Or(item.State, "error"), item.Fingerprint}
		add := func(name, value string) {
			if value != "" {
				fields = append(fields, name+"="+printable(value))
			}
		}
		add("id", item.ID)
		add("url", item.URL)
		add("last", item.LastOutcome)
		add("subject", item.Subject)
		add("run", item.RunID)
		fmt.Fprintln(&b, strings.Join(fields, " "))
		for _, warning := range item.Warnings {
			fmt.Fprintf(&b, "  warning: %s\n", printable(warning))
		}
		if item.Error != nil {
			fmt.Fprintf(&b, "  error: %s: %s\n", printable(item.Error.Kind), printable(item.Error.Message))
		}
	}
	_, err := io.WriteString(cmd.OutOrStdout(), b.String())
	return err
}

// trackerStatusScope says which receipt roots `ci status --with-tracker` may read. Reading the
// block of a root ends in running the tracker command declared there, and a receipt can name any
// directory, so only the current checkout, its declared subprojects and the --root values do.
type trackerStatusScope struct {
	allowed []string // with symlinks resolved
	outside string   // why any other directory is skipped
}

func newTrackerStatusScope(roots []string) *trackerStatusScope {
	s := &trackerStatusScope{outside: "not the current checkout, a declared subproject or a --root"}
	dirs := slices.Clone(roots)
	if c, err := loadConfig(config.ForCI()); err != nil {
		s.outside = "not a --root, and the current config cannot be loaded: " + strings.ReplaceAll(err.Error(), "\n", "; ")
	} else {
		dirs = append(dirs, trackerProjectDirs(c)...)
	}
	for _, dir := range dirs {
		abs, err := filepath.Abs(dir)
		if err != nil {
			continue
		}
		if resolved, err := filepath.EvalSymlinks(abs); err == nil {
			s.allowed = append(s.allowed, resolved)
		}
	}
	return s
}

// resolve returns the directory to read for the root of a receipt. A path that cannot be
// resolved has no identity to compare, so it is skipped.
func (s *trackerStatusScope) resolve(root string) (string, error) {
	// A relative path would be read against the current directory.
	if !filepath.IsAbs(root) {
		return "", errors.New("skipped, the path is not absolute")
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", errors.New("skipped, the path cannot be resolved")
	}
	if !slices.Contains(s.allowed, resolved) {
		return "", errors.New("skipped, " + s.outside)
	}
	return resolved, nil
}

// attachTrackerStatus adds the state of each linked item to the receipts being shown. The block
// is that of the current config at each receipt's Root, for the roots that trackerStatusScope
// allows; roots holds the --root values. Nothing here changes the exit code: a skipped root or a
// missing block is one warning line and a failed lookup stays on its item.
func attachTrackerStatus(cmd *cobra.Command, roots []string, reports []cirun.Report) {
	out := &trackerSummary{w: cmd.ErrOrStderr()}
	signalCtx, finish, err := lifecycleCommandContext(cmd, nil)
	if err != nil {
		out.line("warning: no tracker status: %s", err)
		return
	}
	defer finish(nil)
	type owner struct {
		config *config.Config
		lookup *trackerLookup
	}
	owners := map[string]*owner{}
	var scope *trackerStatusScope // made for the first receipt that reported
	type answer struct {
		item    *tracker.RemoteItem
		failure *tracker.Error
	}
	answers := map[string]answer{}
	ctx, cancel := context.WithTimeout(signalCtx, tracker.RunLimit)
	defer cancel()

	subprojects := map[string][]string{}
	for _, run := range reports {
		if run.Subproject != "" && !slices.Contains(subprojects[run.Root], run.Subproject) {
			subprojects[run.Root] = append(subprojects[run.Root], run.Subproject)
		}
	}
	for i := range reports {
		run := &reports[i]
		if run.Tracker == nil || len(run.Tracker.Items) == 0 {
			continue
		}
		o := owners[run.Root]
		if o == nil {
			o = &owner{}
			owners[run.Root] = o
			if scope == nil {
				scope = newTrackerStatusScope(roots)
			}
			dir, err := scope.resolve(run.Root)
			if err == nil {
				o.config, err = trackerConfigAt(dir)
			}
			if err != nil {
				out.line("warning: no status for the items of %q: %s", run.Root, strings.ReplaceAll(err.Error(), "\n", "; "))
			}
		}
		if o.config == nil {
			continue
		}
		if o.lookup == nil {
			o.lookup = newTrackerLookup(ctx, o.config, subprojects[run.Root])
			for _, note := range o.lookup.notes {
				out.line("%s", note)
			}
		}
		for j := range run.Tracker.Items {
			item := &run.Tracker.Items[j]
			if !trackerFingerprintFormat.MatchString(item.Fingerprint) {
				continue
			}
			key := run.Root + "\x00" + item.Fingerprint + "\x00" + item.ID
			a, ok := answers[key]
			if !ok {
				var warnings []string
				a.item, warnings, a.failure = o.lookup.read(ctx, item.Fingerprint, item.ID)
				answers[key] = a
				for _, warning := range warnings {
					out.line("warning: %s", warning)
				}
			}
			switch {
			case a.failure != nil:
				item.LookupError = trackerLookupError(item.Fingerprint, a.failure)
			case a.item == nil:
				item.State = trackerStateNotFound
			default:
				item.ID, item.URL, item.State = a.item.ID, a.item.URL, string(a.item.State)
			}
		}
	}
}

// trackerConfigAt returns the config whose directory is root, with a usable tracker block.
func trackerConfigAt(root string) (*config.Config, error) {
	c, err := config.Load(root, config.ForCI())
	if err != nil {
		return nil, err
	}
	// Load searches upward, and a parent's block is not the owner of a child's run.
	if !sameDirectory(c.FileDir(), root) {
		return nil, errors.New("there is no dva.yml there any more")
	}
	if err := trackerConfigured(c); err != nil {
		return nil, err
	}
	return c, nil
}
