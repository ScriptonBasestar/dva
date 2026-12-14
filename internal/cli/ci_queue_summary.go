package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

type queueSummaryDocument struct {
	AsOf                 time.Time      `json:"as_of"`
	Pending              int            `json:"pending"`
	Running              int            `json:"running"`
	PendingClasses       map[string]int `json:"pending_estimated_classes"`
	PendingProfiles      map[string]int `json:"pending_profiles"`
	PendingLastReasons   map[string]int `json:"pending_last_drain_reasons"`
	PendingAgeSamples    int            `json:"pending_age_samples"`
	PendingAgeUnknown    int            `json:"pending_age_unknown"`
	PendingAgeP50Seconds *int64         `json:"pending_age_p50_seconds"`
	PendingAgeP95Seconds *int64         `json:"pending_age_p95_seconds"`
	OldestAgeSeconds     *int64         `json:"oldest_pending_age_seconds"`
	RetainedRequested24h int            `json:"retained_requested_24h"`
	RetainedFinished24h  int            `json:"retained_finished_24h"`
	ExitCode             int            `json:"exit_code"`
}

func queueSummary(records []cirun.QueueRequestRecord, now time.Time) queueSummaryDocument {
	doc := queueSummaryDocument{AsOf: now, PendingClasses: map[string]int{}, PendingProfiles: map[string]int{}, PendingLastReasons: map[string]int{}}
	ages := make([]int64, 0, len(records))
	cutoff := now.Add(-24 * time.Hour)
	for _, r := range records {
		if !r.RequestedAt.IsZero() && !r.RequestedAt.Before(cutoff) && !r.RequestedAt.After(now) {
			doc.RetainedRequested24h++
		}
		if !r.FinishedAt.IsZero() && !r.FinishedAt.Before(cutoff) && !r.FinishedAt.After(now) {
			doc.RetainedFinished24h++
		}
		switch r.State {
		case cirun.RequestRunning:
			doc.Running++
		case cirun.RequestPending:
			doc.Pending++
			class := r.EffectiveEstimate().Class
			if class == "" {
				class = "unknown"
			}
			doc.PendingClasses[class]++
			doc.PendingProfiles[r.Profile]++
			doc.PendingLastReasons[cirun.QueueReasonGroup(r.LastDrainReason())]++
			if r.RequestedAt.IsZero() || r.RequestedAt.After(now) {
				doc.PendingAgeUnknown++
			} else {
				ages = append(ages, int64(now.Sub(r.RequestedAt).Seconds()))
			}
		}
	}
	slices.Sort(ages)
	doc.PendingAgeSamples = len(ages)
	if len(ages) > 0 {
		p50, p95, oldest := ages[(len(ages)*50+99)/100-1], ages[(len(ages)*95+99)/100-1], ages[len(ages)-1]
		doc.PendingAgeP50Seconds, doc.PendingAgeP95Seconds, doc.OldestAgeSeconds = &p50, &p95, &oldest
	}
	return doc
}

func runQueueSummary(cmd *cobra.Command) error {
	store, err := requestStore()
	var records []cirun.QueueRequestRecord
	if err == nil {
		records, err = store.List(true)
	}
	if err != nil {
		fields := storeErrorFields(err)
		return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 5}, requestLine(fields), 5)
	}
	doc := queueSummary(records, time.Now().UTC())
	var b strings.Builder
	fmt.Fprintf(&b, "pending %d running %d; retained last 24h requested %d finished %d", doc.Pending, doc.Running, doc.RetainedRequested24h, doc.RetainedFinished24h)
	fmt.Fprintf(&b, "\npending estimated classes %v\npending profiles %v\npending last drain reasons %v", doc.PendingClasses, doc.PendingProfiles, doc.PendingLastReasons)
	if doc.OldestAgeSeconds != nil {
		fmt.Fprintf(&b, "\npending age seconds p50 %d p95 %d oldest %d (samples %d, unknown %d)", *doc.PendingAgeP50Seconds, *doc.PendingAgeP95Seconds, *doc.OldestAgeSeconds, doc.PendingAgeSamples, doc.PendingAgeUnknown)
	}
	b.WriteString("\nCounts cover retained records only. Last drain reasons are historical, not current eligibility.")
	return printRequestDocument(cmd.OutOrStdout(), doc, b.String(), 0)
}

type queueExplainDocument struct {
	RequestID          string                `json:"request_id"`
	State              string                `json:"state"`
	Reason             string                `json:"reason,omitempty"`
	Profile            string                `json:"profile"`
	RequestedAt        time.Time             `json:"requested_at"`
	Attempts           int                   `json:"attempts"`
	Estimated          cirun.RequestEstimate `json:"estimated"`
	LastDrain          *cirun.DrainAttempt   `json:"last_drain,omitempty"`
	CurrentEligibility string                `json:"current_eligibility"`
	ExitCode           int                   `json:"exit_code"`
}

func runQueueExplain(cmd *cobra.Command, id string) error {
	store, err := requestStore()
	var r cirun.QueueRequestRecord
	if err == nil {
		r, err = store.Get(id)
	}
	if err != nil {
		if errors.Is(err, cirun.ErrResultUnavailable) {
			return printRequestDocument(cmd.OutOrStdout(), requestDocument{requestFields{State: cirun.RequestRejected, Reason: "result_unavailable"}, 2}, "result_unavailable", 2)
		}
		if errors.Is(err, cirun.ErrUnknownRequest) {
			fields := requestFields{State: cirun.RequestRejected, Reason: cirun.ReasonUnknownRequest, Detail: err.Error()}
			return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 2}, requestLine(fields), 2)
		}
		fields := storeErrorFields(err)
		return printRequestDocument(cmd.OutOrStdout(), requestDocument{fields, 5}, requestLine(fields), 5)
	}
	doc := queueExplainDocument{RequestID: r.ID, State: r.State, Reason: r.Reason, Profile: r.Profile, RequestedAt: r.RequestedAt, Attempts: r.Attempts, Estimated: r.EffectiveEstimate(), CurrentEligibility: "not evaluated"}
	if len(r.DrainAttempts) > 0 {
		last := r.DrainAttempts[len(r.DrainAttempts)-1]
		// Environment belongs to the full record in queue show, not this summary.
		last.Env = nil
		doc.LastDrain = &last
	}
	text := fmt.Sprintf("request %s: %s profile %s attempts %d estimated class %s", r.ID, r.State, r.Profile, r.Attempts, doc.Estimated.Class)
	if doc.LastDrain == nil {
		text += "\nlast drain decision unobserved"
	} else {
		text += fmt.Sprintf("\nlast drain decision %s at %s: %s", doc.LastDrain.Reason, doc.LastDrain.At.Format(time.RFC3339), doc.LastDrain.Detail)
	}
	text += "\ncurrent eligibility not evaluated; use queue window for the schedule and queue show for the complete record"
	return printRequestDocument(cmd.OutOrStdout(), doc, text, 0)
}

func init() {
	ciQueueCmd.AddCommand(&cobra.Command{
		Use:   "summary",
		Short: "Summarize retained CI queue records",
		Long: `Read the local queue without waiting or starting work. Show pending ages,
estimated classes, profiles, last drain reasons and retained request and finish
counts for the last 24 hours. Use --json for machine-readable output.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runQueueSummary(cmd) },
	})
	ciQueueCmd.AddCommand(&cobra.Command{
		Use:   "explain <request-id>",
		Short: "Explain a request using its recorded drain decisions",
		Long: `Read one retained request and its last drain decision without waiting.
The recorded reason is historical. Use queue window to check current scheduling
conditions and queue show to inspect the complete record. Supports --json.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return runQueueExplain(cmd, args[0]) },
	})
}
