package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
)

// The asynchronous queue (dva TASK-637): `dva ci [profile] --queue` records a
// request and ends, `dva ci queue list|show|result` read the records, and a
// `--queue --wait` that runs out of waiting hands its request to the queue.

var (
	ciQueuePurpose, ciQueueSeries  string
	ciQueuePolicy, ciQueuePriority string
	ciNoDebounce                   bool
	ciRequireCumulative            bool
	ciExecutor                     string
	ciStaged                       bool
	ciHead                         string
	ciBase                         string
	ciRerun                        bool
	ciQueueAll                     bool
	ciQueueReview                  bool
	ciQueueCancelOwn               bool
	ciQueueCancelConfirmed         bool
	ciQueueCancelReason            string
)

// Test seams: the store directory and the intake itself.
var (
	requestStore       = cirun.HostRequestStore
	submitQueueRequest = cirun.SubmitQueueRequest
)

// queueWaitEnded is the reason of a --queue --wait whose waiting ended before
// the profile ran.
const queueWaitEnded = "queue_wait_ended"

// requestExit ends a queue command with code after its document was printed:
// no failure envelope and no ERROR line, like a resource child's exit.
type requestExit struct {
	code  int
	cause error
}

func (e *requestExit) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("queue request exit %d: %v", e.code, e.cause)
	}
	return fmt.Sprintf("queue request exit %d", e.code)
}
func (e *requestExit) Unwrap() error { return e.cause }

// requestFields is what an intake reports about one request: the request ID
// and receipt only when a record exists, the input paths of ignored_input.
type requestFields struct {
	Head           string                 `json:"head,omitempty"`
	StagedTree     string                 `json:"staged_tree,omitempty"`
	StagedParent   string                 `json:"staged_parent,omitempty"`
	Capacity       *cirun.QueueCapacity   `json:"capacity,omitempty"`
	EnvDifferences map[string][]string    `json:"retained_env_differences,omitempty"`
	Resolution     *cirun.QueueResolution `json:"resolution,omitempty"`
	Warnings       []string               `json:"warnings,omitempty"`
	cirun.QueueIntent
	RequestID   string                  `json:"request_id,omitempty"`
	Intake      string                  `json:"intake,omitempty"`
	State       string                  `json:"state"`
	Reason      string                  `json:"reason,omitempty"`
	Receipt     string                  `json:"receipt,omitempty"`
	Paths       []string                `json:"paths,omitempty"`
	Detail      string                  `json:"detail,omitempty"`
	Replacement *cirun.QueueReplacement `json:"replacement,omitempty"`
}

type requestDocument struct {
	requestFields
	ExitCode int `json:"exit_code"`
}

type handoffDocument struct {
	Reason   string        `json:"reason"`
	Detail   string        `json:"detail"`
	Handoff  requestFields `json:"handoff"`
	ExitCode int           `json:"exit_code"`
}

func requestFieldsFor(r cirun.IntakeResult) requestFields {
	f := requestFields{Capacity: r.Capacity, EnvDifferences: r.EnvDifferences, Resolution: r.Resolution, Warnings: r.Warnings, Intake: r.Intake, State: r.State, Reason: r.Reason, Paths: r.Paths, Detail: r.Detail}
	if r.Record != nil {
		if r.Record.StagedTree != "" {
			f.Head, f.StagedTree, f.StagedParent = r.Record.Head, r.Record.StagedTree, r.Record.StagedParent
		}
		f.QueueIntent = r.Record.QueueIntent
		f.RequestID, f.Receipt = r.Record.ID, r.Record.Receipt
		replacement := r.Record.Replacement()
		f.Replacement = &replacement
	}
	return f
}

// requestLine is the text form of an intake result.
func requestLine(f requestFields) string {
	var b strings.Builder
	if f.RequestID != "" {
		fmt.Fprintf(&b, "request %s: %s", f.RequestID, f.State)
		if f.Head != "" {
			fmt.Fprintf(&b, " staged snapshot %s tree %s parent %s", f.Head, f.StagedTree, f.StagedParent)
		}
		if f.Intake != "" {
			fmt.Fprintf(&b, " (%s)", f.Intake)
		}
	} else {
		fmt.Fprintf(&b, "request %s", f.State)
	}
	if f.Reason != "" {
		fmt.Fprintf(&b, " reason %s", f.Reason)
	}
	if f.Receipt != "" {
		fmt.Fprintf(&b, " receipt %s", f.Receipt)
	}
	if len(f.Paths) > 0 {
		fmt.Fprintf(&b, " paths %s", strings.Join(f.Paths, ", "))
	}
	if f.Detail != "" {
		fmt.Fprintf(&b, ": %s", f.Detail)
	}
	for _, warning := range f.Warnings {
		if warning == cirun.PurposeUnverified {
			b.WriteString(" (agent purpose reference missing; supply DVA_CI_PURPOSE_REF=user:<instruction-id> or required:<gate-id> on future submissions)")
		}
		if warning == cirun.IntakeWarningPurposeOmitted {
			b.WriteString(" (agent omitted --queue-purpose; specify required, user or optional on future submissions)")
		}
	}
	if f.Replacement != nil {
		fmt.Fprintf(&b, " (%s)", replacementText(*f.Replacement))
	}
	if f.Capacity != nil {
		for _, item := range f.Capacity.Conflicts {
			fmt.Fprintf(&b, "\n  %s %s %s task=%s other_session=%t", item.ID, item.Profile, item.Head, item.Task, item.OtherSession)
		}
	}
	if len(f.EnvDifferences) > 0 {
		fmt.Fprintf(&b, "\nretained requests with different env files: %v", f.EnvDifferences)
	}
	if f.Resolution != nil {
		fmt.Fprintf(&b, "\n%s", resolutionText(f.Resolution))
	}
	return b.String()
}

// printRequestDocument prints doc (JSON with --json, text otherwise) and turns
// its exit code into the command's result: nil for 0, a requestExit otherwise.
func printRequestDocument(w io.Writer, doc any, text string, code int) error {
	return printRequestDocumentWith(output.PrintJSON, w, doc, text, code)
}

// printRequestDocumentWith is printRequestDocument with the JSON printer named,
// for a command whose document has a fixed JSON shape (the window answer is
// one line).
func printRequestDocumentWith(printJSON func(any) error, w io.Writer, doc any, text string, code int) error {
	var err error
	if jsonOutput {
		err = printJSON(doc)
	} else {
		_, err = fmt.Fprintln(w, text)
	}
	if err != nil {
		return err
	}
	if code == 0 {
		return nil
	}
	return &requestExit{code: code}
}

func storeErrorFields(err error) requestFields {
	return requestFields{State: cirun.RequestError, Reason: cirun.ReasonStoreError, Detail: err.Error()}
}

// submitRequest runs the intake from the current directory. The error is only
// an untyped internal failure; refusals and store errors are results.
func submitRequest(ctx context.Context, in cirun.IntakeRequest) (cirun.IntakeResult, error) {
	dir, err := os.Getwd()
	if err != nil {
		return cirun.IntakeResult{}, fmt.Errorf("working directory: %w", err)
	}
	in.Dir = dir
	store, err := requestStore()
	if err != nil {
		return cirun.IntakeResult{State: cirun.RequestError, Reason: cirun.ReasonStoreError, Detail: err.Error(), ExitCode: 5}, nil
	}
	return submitQueueRequest(ctx, store, in)
}

// runQueueIntake is `dva ci [profile] --queue` without --wait: it records the
// request or returns the key's request or result, and starts no step.
func runQueueIntake(cmd *cobra.Command, args []string) (retErr error) {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	profile := config.DefaultCIProfileName
	if len(args) != 0 {
		profile = args[0]
	}
	path := cirun.IntakePathCheckout
	if cmd.Flags().Changed("head") {
		path = cirun.IntakePathExplicitHead
	}
	var tty *os.File
	if ciQueuePriority == "urgent" {
		var err error
		tty, err = manualUrgentTTY()
		if err != nil {
			return err
		}
		defer func() {
			if err := tty.Close(); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("close urgent confirmation terminal: %w", err))
			}
		}()
	}
	result, err := submitRequest(ctx, cirun.IntakeRequest{
		ManualUrgent: tty != nil,
		Profile:      profile, Subproject: ciSubproject, Fresh: ciFresh,
		IntakePath: path, Policy: ciQueuePolicy, Priority: ciQueuePriority, NoDebounce: ciNoDebounce, RequireCumulative: ciRequireCumulative,
		QueueIntent: cirun.QueueIntent{QueuePurpose: ciQueuePurpose, QueueSeries: ciQueueSeries},
		Staged:      ciStaged, Executor: ciExecutor, Head: ciHead, Base: ciBase, CheckDirty: !ciStaged && !cmd.Flags().Changed("head"), Rerun: ciRerun,
	})
	if err != nil {
		return err
	}
	if ciQueuePriority == "urgent" && result.Record != nil && result.Record.State == cirun.RequestPending {
		if err := offerUrgentYield(ctx, tty, result.Record.ID); err != nil {
			result.Detail += " urgent request queued; deferral unavailable: " + err.Error()
		}
	}
	fields := requestFieldsFor(result)
	return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, result.ExitCode}, requestLine(fields), result.ExitCode)
}

// queueHandoff hands a --queue --wait whose waiting ended to the asynchronous
// queue with the synchronous request's commit, profile, subproject and fresh.
// It exits 1 whatever the handoff did: this call got no result.
func queueHandoff(ctx context.Context, cmd *cobra.Command, profile string, waitErr error, finishConsole func() error) error {
	wait, ok := errors.AsType[*cirun.QueueWaitError](waitErr)
	if !ok || wait.Head == "" {
		return fmt.Errorf("queue wait ended without the keyed commit for the handoff: %w", waitErr)
	}
	result, err := submitRequest(ctx, cirun.IntakeRequest{
		Profile: profile, Subproject: ciSubproject, Fresh: ciFresh,
		IntakePath: cirun.IntakePathWaitHandoff,
		Head:       wait.Head, CheckDirty: true,
	})
	if err != nil {
		return errors.Join(waitErr, err)
	}
	fields := requestFieldsFor(result)
	// The request is recorded; only its document waits for the console.
	detail := waitErr.Error()
	if err := finishConsole(); err != nil {
		detail += "; " + err.Error()
	}
	doc := handoffDocument{Reason: queueWaitEnded, Detail: detail, Handoff: fields, ExitCode: 1}
	text := fmt.Sprintf("CI %s: %s; handoff: %s", queueWaitEnded, detail, requestLine(fields))
	err = printRequestDocument(cmd.OutOrStdout(), doc, text, 1)
	if exit, ok := errors.AsType[*requestExit](err); ok {
		exit.cause = waitErr
	}
	return err
}

// queueListEntry is one request in `dva ci queue list`.
type queueListEntry struct {
	Priority cirun.PriorityObservation `json:"priority"`
	cirun.QueueIntent
	Submitter        *cirun.QueueSubmission `json:"submitter,omitempty"`
	Review           *cirun.QueueReview     `json:"review,omitempty"`
	RequestID        string                 `json:"request_id"`
	State            string                 `json:"state"`
	Profile          string                 `json:"profile"`
	Subproject       string                 `json:"subproject,omitempty"`
	Head             string                 `json:"head"`
	Top              string                 `json:"top"`
	RelPath          string                 `json:"rel_path"`
	RequestedAt      time.Time              `json:"requested_at"`
	Attempts         int                    `json:"attempts"`
	Reason           string                 `json:"reason,omitempty"`
	LastDrainReason  string                 `json:"last_drain_reason,omitempty"`
	LastDrainGroup   string                 `json:"last_drain_group"`
	LiveJoins        *uint64                `json:"live_joins,omitempty"`
	WaitStart        time.Time              `json:"wait_start,omitzero"`
	SupersededBy     string                 `json:"superseded_by,omitempty"`
	FirstClaimWaitMS *int64                 `json:"first_claim_wait_ms,omitempty"`
}

type queueListDocument struct {
	Requests []queueListEntry `json:"requests"`
	ExitCode int              `json:"exit_code"`
}

type queueShowDocument struct {
	Resolution  *cirun.QueueResolution    `json:"resolution,omitempty"`
	Priority    cirun.PriorityObservation `json:"priority"`
	Binding     string                    `json:"binding,omitempty"`
	Replacement cirun.QueueReplacement    `json:"replacement"`
	queueSource
	cirun.QueueRequestRecord
	ExitCode int `json:"exit_code"`
}

func runQueueList(cmd *cobra.Command, all bool) error {
	store, err := requestStore()
	if err == nil {
		var records []cirun.QueueRequestRecord
		if records, err = store.List(all); err == nil {
			doc := queueListDocument{Requests: []queueListEntry{}}
			var reviews map[string]cirun.QueueReview
			if ciQueueReview {
				reviews = cirun.ReviewQueue(cmd.Context(), records)
			}
			now := time.Now()
			lines := make([]string, 0, len(records))
			for _, r := range records {
				var wait *int64
				if !r.FirstClaimedAt.IsZero() && !r.RequestedAt.IsZero() && !r.FirstClaimedAt.Before(r.RequestedAt) {
					ms := r.FirstClaimedAt.Sub(r.RequestedAt).Milliseconds()
					wait = &ms
				}
				last := r.LastDrainReason()
				priority := r.PriorityAt(now)
				doc.Requests = append(doc.Requests, queueListEntry{
					Priority: priority, QueueIntent: r.QueueIntent,
					Submitter: firstQueueSubmitter(r),
					LiveJoins: r.LiveJoins, FirstClaimWaitMS: wait, WaitStart: r.WaitStart(), SupersededBy: r.SupersededBy,
					RequestID: r.ID, State: r.State, Profile: r.Profile, Subproject: r.Subproject,
					Head: r.Head, Top: r.Top, RelPath: r.RelPath, RequestedAt: r.RequestedAt,
					Attempts: r.Attempts, Reason: r.Reason, LastDrainReason: last,
					LastDrainGroup: cirun.QueueReasonGroup(last),
				})
				line := fmt.Sprintf("%s %s %s %s %s:%s attempts %d", r.ID, r.State, r.Profile, r.Head, r.Top, r.RelPath, r.Attempts)
				line += priorityText(priority)
				if review, ok := reviews[r.ID]; ok {
					doc.Requests[len(doc.Requests)-1].Review = &review
					if review.Class != "" {
						line += " estimated_class " + review.Class
					}
					if review.NewerID != "" {
						line += " " + review.Relation + " to " + review.NewerID
					}
				}
				if last != "" {
					line += " last " + last
				}
				lines = append(lines, line)
			}
			text := "no queued requests"
			if len(lines) > 0 {
				text = strings.Join(lines, "\n")
			}
			return printRequestDocument(cmd.OutOrStdout(), doc, text, 0)
		}
	}
	fields := storeErrorFields(err)
	return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 5}, requestLine(fields), 5)
}

func priorityText(p cirun.PriorityObservation) string {
	text := " priority " + p.Base + " source " + p.Source
	if p.Effective != "" {
		text += " effective " + p.Effective
	}
	return text
}

func runQueueShow(cmd *cobra.Command, id string) error {
	var binding string
	bound := cmd.Flags().Changed("with-binding") && cmd.Flags().Lookup("with-binding").Value.String() == "true"
	store, err := requestStore()
	var rec cirun.QueueRequestRecord
	if err == nil {
		if bound {
			rec, binding, err = store.GetBound(id)
		} else {
			rec, err = store.Get(id)
		}
	}
	switch {
	case err == nil:
		var text strings.Builder
		text.WriteString(requestLine(requestFields{RequestID: rec.ID, State: rec.State, Reason: rec.Reason, Receipt: rec.Receipt}))
		fmt.Fprintf(&text, "\nprofile %s head %s root %s attempts %d", rec.Profile, rec.Head, rec.Root, rec.Attempts)
		priority := rec.PriorityAt(time.Now())
		text.WriteString(priorityText(priority))
		replacement, source := rec.Replacement(), queueSourceOf(rec)
		fmt.Fprintf(&text, "\n%s\n%s", replacementText(replacement), source.text())
		for _, a := range rec.DrainAttempts {
			fmt.Fprintf(&text, "\ndrain %s %s", a.At.Format(time.RFC3339), a.Reason)
			if a.Detail != "" {
				fmt.Fprintf(&text, ": %s", a.Detail)
			}
		}
		var resolution *cirun.QueueResolution
		if rec.HasSuccessorLookup() {
			resolution = store.ResolveSuccessor(queueLookupContext(cmd), id)
			fmt.Fprintf(&text, "\n%s", resolutionText(resolution))
		}
		return printRequestDocument(cmd.OutOrStdout(), queueShowDocument{Resolution: resolution, Priority: priority, Replacement: replacement, queueSource: source, QueueRequestRecord: rec, Binding: binding}, text.String(), 0)
	case errors.Is(err, cirun.ErrResultUnavailable):
		return printRequestDocument(cmd.OutOrStdout(), requestDocument{requestFields{State: cirun.RequestRejected, Reason: "result_unavailable"}, 2}, "result_unavailable", 2)
	case errors.Is(err, cirun.ErrUnknownRequest):
		fields := requestFields{State: cirun.RequestRejected, Reason: cirun.ReasonUnknownRequest, Detail: err.Error()}
		return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 2}, requestLine(fields), 2)
	default:
		fields := storeErrorFields(err)
		return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 5}, requestLine(fields), 5)
	}
}

func runQueueCancel(cmd *cobra.Command, id string) error {
	store, err := requestStore()
	var rec cirun.QueueRequestRecord
	if err == nil {
		switch {
		case ciQueueCancelOwn && ciQueueCancelConfirmed:
			err = fmt.Errorf("%w: choose one cancellation mode", cirun.ErrRequestNotCancellable)
		case ciQueueCancelOwn:
			rec, err = store.CancelOwnSession(id, ciQueueCancelReason)
		case ciQueueCancelConfirmed:
			rec, err = store.Cancel(id, "user-confirmed single request")
		case detectAgentEnvironment() || os.Getenv("CODEX_THREAD_ID") != "" || os.Getenv("CLAUDE_SESSION_ID") != "":
			err = fmt.Errorf("%w: agent cancellation requires --own-session or a separate user confirmation for this ID", cirun.ErrRequestNotCancellable)
		default:
			rec, err = store.Cancel(id, ciQueueCancelReason)
		}
	}
	if err == nil {
		fields := requestFields{RequestID: rec.ID, State: rec.State, Reason: rec.Reason}
		return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 0}, requestLine(fields), 0)
	}
	if errors.Is(err, cirun.ErrUnknownRequest) || errors.Is(err, cirun.ErrRequestNotCancellable) {
		fields := requestFields{State: cirun.RequestRejected, Reason: "cancel_refused", Detail: err.Error()}
		return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 2}, requestLine(fields), 2)
	}
	fields := storeErrorFields(err)
	return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 5}, requestLine(fields), 5)
}

// ciQueueCmd groups the queue's commands. list and show read request records;
// list --review also checks local Git ancestry. window reads the schedule, policy and host load: no
// project config, no lease, no worktree, no wait. drain (dva TASK-639) is the
// one that runs requests. There is no command that waits for a request ID; an
// unknown subcommand is an error.
var ciQueueCmd = &cobra.Command{
	Use:   "queue",
	Short: "Inspect and drain asynchronous CI requests queued with dva ci --queue",
	Long:  "Read queued CI requests (list, show, result), cancel one pending request (cancel), check the schedule (window), or run pending requests (drain). Cancel records a terminal non-success state and never stops a running process. Use classify to inspect a pinned request without submitting it (JSON schema dva-ci-classification/1).",
}

func init() {
	var sources, consolidation, followups bool
	var filter queueSourcesFilter
	listCmd := &cobra.Command{
		Use: "list", Short: "List queued CI requests in request order", Args: cobra.NoArgs,
		Long: "List live queued CI requests (pending or running) in request order with each request's last drain reason. --all also lists finished requests the store still keeps. Exit 0, or 5 when the request store cannot be read.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if followups {
				if sources || consolidation || ciQueueAll || ciQueueReview || filter != (queueSourcesFilter{}) {
					return fmt.Errorf("--followups cannot be combined with other list modes")
				}
				return runQueueFollowups(cmd)
			}
			if consolidation {
				if sources || ciQueueAll || ciQueueReview || filter != (queueSourcesFilter{}) {
					return fmt.Errorf("--consolidation cannot be combined with other list modes")
				}
				store, err := requestStore()
				if err != nil {
					return err
				}
				doc, err := store.PreviewConsolidation(queueLookupContext(cmd))
				if err != nil {
					return err
				}
				disabled := 0
				for _, policy := range doc.Stored {
					if !policy.Enabled {
						disabled++
					}
				}
				text := fmt.Sprintf("pending %d -> %d, estimated runs saved %d, incomplete %t\nstored replacement disabled %d (before recheck)\nreplacements %v\nretained after recheck %v", doc.Before, doc.After, doc.Saved, doc.Incomplete, disabled, doc.Replacements, doc.Retained)
				return printRequestDocument(cmd.OutOrStdout(), doc, text, 0)
			}
			if !sources {
				if filter != (queueSourcesFilter{}) {
					return fmt.Errorf("source filters require --sources")
				}
				return runQueueList(cmd, ciQueueAll)
			}
			if ciQueueReview {
				return fmt.Errorf("--sources and --review cannot be combined")
			}
			store, err := requestStore()
			if err == nil {
				var records []cirun.QueueRequestRecord
				records, err = store.List(ciQueueAll)
				if err == nil {
					return printQueueSources(cmd, records, filter)
				}
			}
			return printRequestDocument(cmd.OutOrStdout(), requestDocument{storeErrorFields(err), 5}, "queue store unavailable", 5)
		},
	}
	listCmd.Flags().BoolVar(&consolidation, "consolidation", false, "Preview target replacements at drain without changing requests")
	listCmd.Flags().BoolVar(&followups, "followups", false, "List retained requests and direct outcomes for the current Git clone as JSON")
	listCmd.Flags().BoolVar(&sources, "sources", false, "Group retained submissions by origin and profile, with distinct request counts and unknown legacy origins")
	listCmd.Flags().StringVar(&filter.Runtime, "runtime", "", "Filter --sources by exact runtime")
	listCmd.Flags().StringVar(&filter.Host, "host", "", "Filter --sources by exact submitter host ID")
	listCmd.Flags().StringVar(&filter.Task, "task", "", "Filter --sources by exact task ID")
	listCmd.Flags().StringVar(&filter.Profile, "profile", "", "Filter --sources by exact profile")
	listCmd.Flags().StringVar(&filter.Repository, "repository", "", "Filter --sources by exact repository ID")
	listCmd.Flags().BoolVar(&ciQueueAll, "all", false, "Also list finished requests")
	listCmd.Flags().BoolVar(&ciQueueReview, "review", false, "Show estimated classes and compare unattempted pending heads with the latest in scope using local Git; never cancel")
	cancelCmd := &cobra.Command{
		Use: "cancel <request-id>", Short: "Cancel one pending request owned by this user", Args: cobra.ExactArgs(1),
		Long: "Cancel one exact pending request under the store lock. Agents use --own-session for exclusive local work of any purpose. For other requests, first ask the user about this ID and use --user-confirmed only after an explicit yes. This flag reports consent, it does not authenticate it. No bulk agent cancellation. Running and claimed requests are refused. Exit 0 on cancellation, 2 on refusal, or 5 on store error.",
		RunE: func(cmd *cobra.Command, args []string) error { return runQueueCancel(cmd, args[0]) },
	}
	cancelCmd.Flags().BoolVar(&ciQueueCancelOwn, "own-session", false, "Only cancel exclusive pending work submitted by this agent session")
	cancelCmd.Flags().BoolVar(&ciQueueCancelConfirmed, "user-confirmed", false, "Report explicit user confirmation for this single pending request ID")
	cancelCmd.Flags().StringVar(&ciQueueCancelReason, "reason", "", "Optional single-line cancellation reason, at most 512 bytes")
	cancelCmd.MarkFlagsMutuallyExclusive("own-session", "user-confirmed")
	cancelCmd.MarkFlagsMutuallyExclusive("reason", "user-confirmed")
	registerCommands(ciQueueCmd, outputJSONDoc, cancelCmd)
	showCmd := &cobra.Command{
		Use: "show <request-id>", Short: "Show one queued CI request by ID", Args: cobra.ExactArgs(1),
		Long: "Show a queued CI request's state, reason, receipt, attempts and drain attempts. It reads once and never waits. Exit 0 whatever the request's result, 2 (unknown_request) for an unknown ID, 5 when the request store cannot be read.",
		RunE: func(cmd *cobra.Command, args []string) error { return runQueueShow(cmd, args[0]) },
	}
	showCmd.Flags().Bool("with-binding", false, "Include a record binding in JSON for comparison with queue result")
	registerCommands(ciQueueCmd, outputJSONDoc, listCmd, showCmd, queueResultCommand())
	registerCommands(ciCmd, outputGroup, ciQueueCmd)
	setGroupParentBehavior(ciQueueCmd)
}

func confirmUrgentYield(tty io.ReadWriter, r cirun.QueueRequestRecord) bool {
	if _, err := fmt.Fprintf(tty, "Interrupt optional %s (%s, %.12s) and requeue it from the start for urgent CI? [yes/no, default no] ", r.ID, r.Profile, r.Head); err != nil {
		return false
	}
	line, err := bufio.NewReader(tty).ReadString('\n')
	return err == nil && strings.EqualFold(strings.TrimSpace(line), "yes")
}

func manualUrgentTTY() (*os.File, error) {
	if detectAgentEnvironment() || os.Getenv("CODEX_THREAD_ID") != "" || os.Getenv("CI") != "" ||
		os.Getenv("GITLAB_CI") != "" || os.Getenv("PIPECHAIN_BUILD_ID") != "" {
		return nil, errors.New("urgent is for manual terminal submissions only")
	}
	for _, name := range []string{"DVA_CI_RUNTIME", "CE_TASK_ACTOR", "GIT_WORK_ACTOR"} {
		switch strings.ToLower(os.Getenv(name)) {
		case "", "terminal", "ide":
		default:
			return nil, errors.New("urgent is for manual terminal submissions only")
		}
	}
	return bridgeOpenTTY()
}

func offerUrgentYield(ctx context.Context, tty io.ReadWriter, id string) error {
	store, err := requestStore()
	if err != nil {
		return err
	}
	return store.OfferUrgentYield(ctx, id, func(r cirun.QueueRequestRecord) bool {
		return confirmUrgentYield(tty, r)
	})
}
