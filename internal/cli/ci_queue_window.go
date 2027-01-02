package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// `dva ci queue window` (dva TASK-638 «창 질의») answers the host's scheduled
// runner: may a job of this class and these limits start now? It decides only
// through the schedule functions the queue itself uses (cirun.ReadSchedule,
// CheckPolicy, EffectiveLimit, Gate, SampleHost), reads only the schedule
// file, the policy's aging_interval and the host sample, and changes nothing.
// The answer holds no place: the admission is the later
// `dva resource run --queue-share`.

// Exit codes of the window query. 6 is used by no other dva exit, so an old
// dva without `window` (exit 1) never reads as a hold.
const (
	queueWindowStart = 0
	queueWindowHeld  = 6
	queueWindowError = 2
)

// Test seams: the clock and the host sample.
var (
	queueWindowNow    = time.Now
	queueWindowSample = cirun.SampleHost
)

var queueWindowClass, queueWindowWait, queueWindowExecution, queueWindowSchedule, queueWindowPolicy string

// queueWindowHost is the host sample: the numbers, or the error that kept
// them from being read.
type queueWindowHost struct {
	Load5    *float64 `json:"load5,omitempty"`
	CPUs     int      `json:"cpus"`
	SwapUsed *int64   `json:"swap_used,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// queueWindowDocument is the window query's one document. A decision carries
// start, mode, effective_limit, next_focus_start and host, and reason when
// held; a refusal carries state rejected, reason and detail.
type queueWindowDocument struct {
	Start          bool             `json:"start"`
	Mode           string           `json:"mode,omitempty"`
	State          string           `json:"state,omitempty"`
	Reason         string           `json:"reason,omitempty"`
	Detail         string           `json:"detail,omitempty"`
	EffectiveLimit string           `json:"effective_limit,omitempty"`
	NextFocusStart *time.Time       `json:"next_focus_start"`
	Host           *queueWindowHost `json:"host,omitempty"`
	ExitCode       int              `json:"exit_code"`
}

func queueWindowRejected(reason string, err error) queueWindowDocument {
	return queueWindowDocument{State: cirun.RequestRejected, Reason: reason, Detail: err.Error(), ExitCode: queueWindowError}
}

// queueWindowRequest is the query's input after flag parsing.
type queueWindowRequest struct {
	cores                                    int
	async                                    bool
	class, wait, execution, schedule, policy string
}

// decideQueueWindow is the whole query: flag values first (invalid_request),
// then the schedule and policy (config_error), then Gate.
func decideQueueWindow(req queueWindowRequest) queueWindowDocument {
	if req.class != "heavy" && req.class != "light" {
		return queueWindowRejected(cirun.ReasonInvalidRequest, errors.New("--class must be heavy or light"))
	}
	wait, err := time.ParseDuration(req.wait)
	if err != nil || wait <= 0 {
		return queueWindowRejected(cirun.ReasonInvalidRequest, errors.New("--wait-timeout must be a positive duration"))
	}
	if req.execution == "" {
		return queueWindowRejected(cirun.ReasonInvalidRequest, errors.New("--execution-timeout is required"))
	}
	execution, err := time.ParseDuration(req.execution)
	if err != nil || execution <= 0 {
		return queueWindowRejected(cirun.ReasonInvalidRequest, errors.New("--execution-timeout must be a positive duration"))
	}

	schedule, err := readQueueWindowSchedule(req)
	if err != nil {
		return queueWindowRejected(cirun.ReasonConfigError, err)
	}
	if req.async {
		schedule = schedule.ForAsyncDrain()
	}
	now := queueWindowNow()
	sample := queueWindowSample()
	estimate := cirun.RequestEstimate{Class: req.class, WaitTimeout: req.wait, Timeout: req.execution, Cores: req.cores}
	decision, limit, err := schedule.EstimateGate(now, estimate, sample)
	if err != nil {
		return queueWindowRejected(cirun.ReasonConfigError, err)
	}
	doc := queueWindowDocument{
		Start: decision.Start, Mode: decision.Mode, Reason: decision.Reason,
		EffectiveLimit: limit.String(), Host: &queueWindowHost{CPUs: sample.CPUs},
		ExitCode: queueWindowStart,
	}
	if next := schedule.NextFocusStart(now); !next.IsZero() {
		doc.NextFocusStart = &next
	}
	if sample.Err != nil {
		doc.Host.Error = sample.Err.Error()
	} else {
		doc.Host.Load5, doc.Host.SwapUsed = &sample.Load5, &sample.SwapUsed
	}
	if !decision.Start {
		doc.ExitCode = queueWindowHeld
	}
	return doc
}

func readQueueWindowSchedule(req queueWindowRequest) (*cirun.Schedule, error) {
	schedulePath := req.schedule
	if schedulePath == "" {
		schedulePath = os.Getenv(cirun.ScheduleEnv)
	}
	if schedulePath == "" {
		return nil, fmt.Errorf("no ci schedule: pass --schedule or set %s", cirun.ScheduleEnv)
	}
	schedule, err := cirun.ReadSchedule(schedulePath)
	if err != nil {
		return nil, err
	}
	policyPath, err := resolveResourcePolicyPath(req.policy)
	if err != nil {
		return nil, err
	}
	policy, _, err := resourceadmission.ReadPolicy(policyPath)
	if err != nil {
		return nil, fmt.Errorf("read resource policy: %w", err)
	}
	aging, err := time.ParseDuration(policy.AgingInterval)
	if err != nil {
		return nil, fmt.Errorf("resource policy aging_interval: %w", err)
	}
	if err := schedule.CheckPolicy(aging); err != nil {
		return nil, err
	}
	return schedule, nil
}

// queueWindowLine is the text form of the document.
func queueWindowLine(doc queueWindowDocument) string {
	var b strings.Builder
	switch {
	case doc.State == cirun.RequestRejected:
		fmt.Fprintf(&b, "window rejected reason %s: %s", doc.Reason, doc.Detail)
		return b.String()
	case doc.Start:
		fmt.Fprintf(&b, "window %s: start", doc.Mode)
	default:
		fmt.Fprintf(&b, "window %s: held: %s", doc.Mode, doc.Reason)
	}
	fmt.Fprintf(&b, " (effective limit %s", doc.EffectiveLimit)
	if doc.NextFocusStart != nil {
		fmt.Fprintf(&b, ", next focus %s", doc.NextFocusStart.Format(time.RFC3339))
	}
	b.WriteString(")")
	return b.String()
}

func runQueueWindow(cmd *cobra.Command) error {
	doc := decideQueueWindow(queueWindowRequest{
		class: queueWindowClass, wait: queueWindowWait, execution: queueWindowExecution,
		schedule: queueWindowSchedule, policy: queueWindowPolicy,
	})
	// docs/ci-queue-schedule.md «창 질의»: with --json the answer is one line.
	return printRequestDocumentWith(output.PrintJSONLine, cmd.OutOrStdout(), doc, queueWindowLine(doc), doc.ExitCode)
}

func init() {
	windowCmd := &cobra.Command{
		Use:   "window",
		Short: "Ask whether a queued job of this class and these limits may start now",
		Long: "Answer the host's scheduled runner from the CI schedule: whether a job of --class with --wait-timeout and --execution-timeout (the same flags as dva resource run) may start now. " +
			"It reads only the schedule file (--schedule or $" + cirun.ScheduleEnv + "), the resource policy's aging_interval (--policy or $DVA_RESOURCE_POLICY) and the host load, changes nothing and holds no place. " +
			"Exit 0 when the job may start, 6 when it is held (reason in the document), 2 (state rejected) for config_error (schedule or policy unreadable or refused) or invalid_request (a bad flag value).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return runQueueWindow(cmd) },
	}
	windowCmd.Flags().StringVar(&queueWindowClass, "class", "", "Resource class: heavy or light")
	windowCmd.Flags().StringVar(&queueWindowWait, "wait-timeout", "5m", "Maximum admission wait, as given to dva resource run")
	windowCmd.Flags().StringVar(&queueWindowExecution, "execution-timeout", "", "Maximum child execution time, as given to dva resource run")
	windowCmd.Flags().StringVar(&queueWindowSchedule, "schedule", "", "Absolute path of the CI schedule file (default $"+cirun.ScheduleEnv+")")
	windowCmd.Flags().StringVar(&queueWindowPolicy, "policy", "", "Absolute host policy path (or DVA_RESOURCE_POLICY)")
	registerCommands(ciQueueCmd, outputJSONLine, windowCmd)
}
