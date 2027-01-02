package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

type queueClassGate struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

func classGate(g cirun.GateDecision) queueClassGate {
	if g.Start {
		return queueClassGate{Status: "open"}
	}
	return queueClassGate{Status: "held", Reason: cirun.QueueReasonGroup(g.Reason)}
}

type queueHostGate struct {
	Classes    map[string]queueClassGate `json:"classes,omitempty"`
	Projection *cirun.QueueProjection    `json:"load_projection,omitempty"`
	ObservedAt time.Time                 `json:"observed_at"`
	Status     string                    `json:"status"`
	Mode       string                    `json:"mode,omitempty"`
	Reason     string                    `json:"reason,omitempty"`
}

func queueReservedCores(ctx context.Context) *int {
	path, err := resolveResourcePolicyPath("")
	if err != nil {
		return nil
	}
	policy, digest, err := resourceadmission.ReadPolicy(path)
	if err != nil {
		return nil
	}
	dir, err := resourceStateDirectory()
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	entries, err := resourceadmission.StatusForPolicy(ctx, dir, policy, digest)
	if err != nil {
		return nil
	}
	return cirun.QueueReservations(entries)
}

// Observe the shared gate and independent workload estimates.
// Never copy config paths, probe errors or per-request details into the summary.
func observeQueueHost(ctx context.Context, records []cirun.QueueRequestRecord) *queueHostGate {
	schedule, err := readQueueWindowSchedule(queueWindowRequest{})
	view := &queueHostGate{ObservedAt: queueWindowNow(), Status: "unavailable"}
	if err != nil {
		view.Reason = cirun.ReasonConfigError
		return view
	}
	schedule = schedule.ForAsyncDrain()
	host := queueWindowSample()
	gate := cirun.QueueHostGate(schedule, view.ObservedAt, host, records)
	view.Mode = gate.Mode
	if gate.Mode == "load" && host.Err == nil {
		view.Projection = cirun.ProjectQueue(schedule, view.ObservedAt, host, records, queueReservedCores(ctx))
	}
	if host.Err != nil {
		view.Reason = "host_load_unreadable"
		return view
	}
	// The shared gate already evaluated light. Use the same sample, without
	// request-specific runtime, for heavy (including focus worker settings).
	light := classGate(gate)
	view.Status, view.Reason = light.Status, light.Reason
	view.Classes = map[string]queueClassGate{"light": light, "heavy": classGate(schedule.Gate(view.ObservedAt, true, 0, host))}
	return view
}

type queueSummaryDocument struct {
	Forecast             queueForecast                  `json:"forecast"`
	Guidance             []string                       `json:"guidance,omitempty"`
	OptionalRetention    map[string]int                 `json:"optional_retention"`
	Trend                *cirun.QueuePressure           `json:"queue_pressure"`
	Effective            map[string]int                 `json:"superseded_effective_results,omitempty"`
	PendingPriorities    map[string]int                 `json:"pending_priorities"`
	PendingEffective     map[string]int                 `json:"pending_effective_priorities"`
	PendingRepositories  map[string]int                 `json:"pending_repositories"`
	Pressure             queuePressure                  `json:"pending_pressure"`
	Flow                 retainedFlow                   `json:"retained_flow"`
	History              cirun.PendingHistory           `json:"pending_history"`
	CurrentHostGate      *queueHostGate                 `json:"current_host_gate,omitempty"`
	PendingPurposes      map[string]int                 `json:"pending_purposes"`
	PendingRetries       queueRetryCounts               `json:"pending_retries"`
	ReplacementStates    map[string]int                 `json:"retained_superseded_by_final_state"`
	AsOf                 time.Time                      `json:"as_of"`
	Pending              int                            `json:"pending"`
	Running              int                            `json:"running"`
	PendingClasses       map[string]int                 `json:"pending_estimated_classes"`
	PendingProfiles      map[string]int                 `json:"pending_profiles"`
	PendingLastReasons   map[string]int                 `json:"pending_last_drain_reasons"`
	PendingAgeSamples    int                            `json:"pending_age_samples"`
	PendingAgeUnknown    int                            `json:"pending_age_unknown"`
	PendingAgeP50Seconds *int64                         `json:"pending_age_p50_seconds"`
	PendingAgeP95Seconds *int64                         `json:"pending_age_p95_seconds"`
	OldestAgeSeconds     *int64                         `json:"oldest_pending_age_seconds"`
	RetainedRequested24h int                            `json:"retained_requested_24h"`
	RetainedFinished24h  int                            `json:"retained_finished_24h"`
	RecentActivity       string                         `json:"retained_24h_activity"`
	PendingAgeBuckets    map[string]int                 `json:"pending_age_buckets"`
	DelayedProfiles      map[string]queueDelayedProfile `json:"pending_24h_profiles"`
	Warnings             []string                       `json:"warnings"`
	ExitCode             int                            `json:"exit_code"`
}

type queueDelayedProfile struct {
	Retries          queueRetryCounts `json:"retries"`
	Count            int              `json:"count"`
	LastDrainReasons map[string]int   `json:"last_drain_reasons"`
}

type queueRetryCounts struct {
	Total    int `json:"total"`
	TimedOut int `json:"timed_out"`
}

func (c *queueRetryCounts) observe(r *cirun.QueueRequestRecord) {
	if r.Attempts > 0 {
		c.Total++
		if r.Reason == "timed_out" {
			c.TimedOut++
		}
	}
}

// Count original cancellations, never credit a replacement's pass to an ancestor.
// The retained store can be incomplete. Memoize resolved tails, including cycles.
func replacementStates(records []cirun.QueueRequestRecord) map[string]int {
	counts := map[string]int{}
	byID := make(map[string]*cirun.QueueRequestRecord, len(records))
	for i := range records {
		byID[records[i].ID] = &records[i]
	}
	resolved := map[string]string{}
	for _, start := range byID {
		if start.State != cirun.RequestCancelled || start.Reason != "superseded" {
			continue
		}
		var chain []string
		state := "unresolved"
		for r := start; r != nil; {
			if cached, ok := resolved[r.ID]; ok {
				state = cached
				break
			}
			if r.State != cirun.RequestCancelled || r.Reason != "superseded" {
				state = r.State
				break
			}
			resolved[r.ID] = "unresolved"
			chain = append(chain, r.ID)
			next := r.ReplacementID()
			if next == "" {
				break
			}
			r = byID[next]
		}
		for _, id := range chain {
			resolved[id] = state
		}
		counts[state]++
	}
	return counts
}

// Retained observations are hints only. A mismatch is not evidence that a
// request can be removed, and cancelled work is not verification throughput.
func (d *queueSummaryDocument) guidance() []string {
	var hints []string
	last := d.Flow.Last
	if d.Pending > 0 && d.Running == 0 && d.OldestAgeSeconds != nil && *d.OldestAgeSeconds >= 3600 &&
		last.FirstClaims == 0 && last.Passed == 0 && last.Failed == 0 {
		hints = append(hints, "No first claims or pass/fail results observed in the last hour with aged work pending. Check the scheduled drain and inspect holds with dva ci queue explain <id>.")
	}
	if d.OptionalRetention["base_mismatch"] > 0 {
		hints = append(hints, "base_mismatch: verify that changing the base preserves all checks before declaring queue_base_independent on both optional latest-pending revisions. Existing requests keep their original scope.")
	}
	if d.OptionalRetention["not_ancestor"] > 0 || d.OptionalRetention["series_mismatch"] > 0 {
		hints = append(hints, "Divergent histories or series: submit routine optional feedback once on the integrated head when it covers the batch. Keep distinct obligations separate.")
	}
	if d.OptionalRetention["environment_mismatch"] > 0 {
		hints = append(hints, "environment_mismatch: compare the declared environment inputs before assuming equivalent coverage.")
	}
	return hints
}

func queueSummary(records []cirun.QueueRequestRecord, now time.Time) queueSummaryDocument {
	doc := queueSummaryDocument{AsOf: now, PendingClasses: map[string]int{}, PendingProfiles: map[string]int{}, PendingLastReasons: map[string]int{}, PendingAgeBuckets: map[string]int{"under_1h": 0, "1h_to_under_24h": 0, "24h_or_more": 0, "unknown": 0}, DelayedProfiles: map[string]queueDelayedProfile{}, Warnings: []string{}}
	doc.Trend = cirun.ObserveQueuePressure(records, now)
	doc.OptionalRetention = cirun.OptionalRetention(records)
	doc.Pressure = pendingPressure(records)
	doc.PendingPriorities = map[string]int{}
	doc.PendingEffective = map[string]int{}
	doc.PendingRepositories = map[string]int{}
	doc.PendingPurposes = map[string]int{}
	doc.ReplacementStates = replacementStates(records)
	doc.Flow = retainedQueueFlow(records, now)
	agedHeavy, runningHeavy := false, false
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
			runningHeavy = runningHeavy || r.EffectiveEstimate().Class == "heavy"
		case cirun.RequestPending:
			doc.Pending++
			priority := r.PriorityAt(now)
			doc.PendingPriorities[priority.Base]++
			doc.PendingEffective[priority.Effective]++
			repo := priority.RepositoryID
			if repo == "" {
				repo = "unknown"
			}
			doc.PendingRepositories[repo]++
			switch r.QueuePurpose {
			case "required", "user", "optional":
				doc.PendingPurposes[r.QueuePurpose]++
			default:
				doc.PendingPurposes["unknown"]++
			}
			doc.PendingRetries.observe(&r)
			doc.History.Observe(&r)
			class := r.EffectiveEstimate().Class
			if class == "" {
				class = "unknown"
			}
			doc.PendingClasses[class]++
			doc.PendingProfiles[r.Profile]++
			doc.PendingLastReasons[cirun.QueueReasonGroup(r.LastDrainReason())]++
			start := r.WaitStart()
			if start.IsZero() || start.After(now) {
				doc.PendingAgeUnknown++
				doc.PendingAgeBuckets["unknown"]++
			} else {
				age := now.Sub(start)
				agedHeavy = agedHeavy || class == "heavy" && age >= time.Hour
				ages = append(ages, int64(age.Seconds()))
				switch {
				case age < time.Hour:
					doc.PendingAgeBuckets["under_1h"]++
				case age < 24*time.Hour:
					doc.PendingAgeBuckets["1h_to_under_24h"]++
				default:
					doc.PendingAgeBuckets["24h_or_more"]++
					profile := doc.DelayedProfiles[r.Profile]
					if profile.LastDrainReasons == nil {
						profile.LastDrainReasons = map[string]int{}
					}
					profile.Count++
					profile.Retries.observe(&r)
					profile.LastDrainReasons[cirun.QueueReasonGroup(r.LastDrainReason())]++
					doc.DelayedProfiles[r.Profile] = profile
				}
			}
		}
	}
	slices.Sort(ages)
	doc.PendingAgeSamples = len(ages)
	if len(ages) > 0 {
		p50, p95, oldest := ages[(len(ages)*50+99)/100-1], ages[(len(ages)*95+99)/100-1], ages[len(ages)-1]
		doc.PendingAgeP50Seconds, doc.PendingAgeP95Seconds, doc.OldestAgeSeconds = &p50, &p95, &oldest
	}
	doc.RecentActivity = "observed"
	if doc.RetainedRequested24h == 0 && doc.RetainedFinished24h == 0 {
		doc.RecentActivity = "none_observed"
	}
	if doc.Pending > 0 {
		if doc.PendingAgeBuckets["24h_or_more"] > 0 {
			doc.Warnings = append(doc.Warnings, "pending_24h_or_more")
		}
		if doc.RecentActivity == "none_observed" {
			doc.Warnings = append(doc.Warnings, "no_retained_activity_24h")
		} else if doc.RetainedRequested24h > doc.RetainedFinished24h {
			doc.Warnings = append(doc.Warnings, "retained_requests_exceed_finishes_24h")
		}
	}
	h := doc.Flow.HeavyLast
	if agedHeavy && !runningHeavy && h.FirstClaims == 0 && h.WorkerClaims == 0 && h.Passed == 0 && h.Failed == 0 {
		doc.Warnings = append(doc.Warnings, "heavy_no_claim_or_result_1h")
	}
	doc.Forecast = queueForecastFor(records, now)
	if doc.Forecast.Action == "consolidate_before_submitting" {
		doc.Warnings = append(doc.Warnings, "heavy_backlog_risk")
	}
	doc.Guidance = doc.guidance()
	if doc.Forecast.Action == "consolidate_before_submitting" {
		doc.Guidance = append(doc.Guidance, "Check matching requests and forecast.classes before submitting optional full. Consolidate on the integrated head. Keep required and user checks.")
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
	now := time.Now().UTC()
	doc := queueSummary(records, now)
	ctx, cancel := context.WithTimeout(queueLookupContext(cmd), 3*time.Second)
	defer cancel()
	doc.Effective = make(map[string]int)
	for _, r := range records {
		if r.State != cirun.RequestCancelled || r.Reason != "superseded" {
			continue
		}
		state := "unresolved"
		if ctx.Err() == nil {
			if res := store.ResolveSuccessor(ctx, r.ID); res != nil {
				state = res.EffectiveResult
			}
		} else {
			state = "not_evaluated"
		}
		doc.Effective[state]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "pending %d running %d; retained last 24h requested %d finished %d", doc.Pending, doc.Running, doc.RetainedRequested24h, doc.RetainedFinished24h)
	if doc.Pending > 0 {
		doc.CurrentHostGate = observeQueueHost(cmd.Context(), records)
		fmt.Fprintf(&b, "\npending priorities %v effective %v repositories %v", doc.PendingPriorities, doc.PendingEffective, doc.PendingRepositories)
		g := doc.CurrentHostGate
		if g.Mode != "focus" && g.Classes["heavy"].Status == "open" && g.Classes["light"].Status == "open" {
			if path, err := resolveResourcePolicyPath(""); err == nil {
				if p, _, err := resourceadmission.ReadPolicy(path); err == nil {
					doc.Forecast = forecastWithPolicy(records, now, p)
				}
			}
		}
		fmt.Fprintf(&b, "\ncurrent host gate %s (before candidate checks)", g.Status)
		if g.Mode != "" {
			fmt.Fprintf(&b, " mode=%s", g.Mode)
		}
		if g.Reason != "" {
			fmt.Fprintf(&b, " reason=%s", g.Reason)
		}
		for _, class := range []string{"light", "heavy"} {
			if v, ok := g.Classes[class]; ok {
				fmt.Fprintf(&b, "\n%s gate %s", class, v.Status)
				if v.Reason != "" {
					fmt.Fprintf(&b, " reason=%s", v.Reason)
				}
			}
		}
		fmt.Fprintf(&b, "\npending purposes %v", doc.PendingPurposes)
	}
	fmt.Fprintf(&b, "\npending retries %d (timed out %d)\nretained superseded requests by final replacement state %v; effective results %v", doc.PendingRetries.Total, doc.PendingRetries.TimedOut, doc.ReplacementStates, doc.Effective)
	fmt.Fprintf(&b, "\npending estimated classes %v\npending profiles %v\npending last drain reasons %v", doc.PendingClasses, doc.PendingProfiles, doc.PendingLastReasons)
	fmt.Fprintf(&b, "\npending age buckets %v\npending 24h or more by profile %v\nretained 24h activity %s", doc.PendingAgeBuckets, doc.DelayedProfiles, doc.RecentActivity)
	fmt.Fprintf(&b, "\noptional retention %v", doc.OptionalRetention)
	day := doc.Flow.Day
	fmt.Fprintf(&b, "\nretained 24h superseded %d expired %d owner cancelled %d joined %d repeated %d", day.Superseded, day.Expired, day.OwnerCancelled, day.Joined, day.Repeated)
	fmt.Fprintf(&b, "\n24h hold events CPU %d device pressure %d swap %d", day.CPUHolds, day.PressureHolds, day.SwapHolds)
	fmt.Fprintf(&b, "\nestimate using profile durations, subject to host gates: clear %s, last heavy finish %s light %s", forecastDuration(doc.Forecast.ClearSeconds), forecastDuration(doc.Forecast.Classes["heavy"].WaitSeconds), forecastDuration(doc.Forecast.Classes["light"].WaitSeconds))
	fmt.Fprintf(&b, "\noptional heavy pending %d/%d, %s", doc.Forecast.OptionalHeavy, doc.Forecast.OptionalLimit, doc.Forecast.Action)
	last := doc.Flow.Last
	fmt.Fprintf(&b, "\nretained last hour requested %d first claims %d passed %d failed %d cancelled %d skipped %d unknown %d",
		last.Requested, last.FirstClaims, last.Passed, last.Failed, last.Cancelled, last.Skipped, last.Unknown)
	fmt.Fprintf(&b, " (superseded within cancelled %d)", last.Superseded)
	h := doc.Flow.HeavyLast
	fmt.Fprintf(&b, "\nheavy last hour first claims %d worker claims %d passed %d failed %d cancelled %d (superseded %d) skipped %d", h.FirstClaims, h.WorkerClaims, h.Passed, h.Failed, h.Cancelled, h.Superseded, h.Skipped)
	for _, hint := range doc.Guidance {
		fmt.Fprintf(&b, "\n%s", hint)
	}
	if doc.OldestAgeSeconds != nil {
		fmt.Fprintf(&b, "\npending age seconds p50 %d p95 %d oldest %d (samples %d, unknown %d)", *doc.PendingAgeP50Seconds, *doc.PendingAgeP95Seconds, *doc.OldestAgeSeconds, doc.PendingAgeSamples, doc.PendingAgeUnknown)
	}
	if len(doc.Warnings) > 0 {
		fmt.Fprintf(&b, "\nwarnings %s", strings.Join(doc.Warnings, ", "))
	}
	b.WriteString("\nCounts cover retained records only. Last drain reasons are historical, not current eligibility.")
	return printRequestDocument(cmd.OutOrStdout(), doc, b.String(), 0)
}

type intakeObservation struct {
	Purpose       string `json:"purpose"`
	Head          string `json:"head"`
	Base          string `json:"base,omitempty"`
	Intake        string `json:"intake_path"`
	PurposeSource string `json:"purpose_source"`
	RetryReason   string `json:"retry_reason,omitempty"`
	Action        string `json:"action"`
}

func intakeDetails(r cirun.QueueRequestRecord) *intakeObservation {
	o := &intakeObservation{Purpose: r.QueuePurpose, Head: r.Head, Base: r.Base, Intake: "unknown", PurposeSource: "unknown", Action: "inspect_result"}
	for _, s := range r.Submissions {
		if s.Outcome != "recorded" {
			continue
		}
		switch s.IntakePath {
		case cirun.IntakePathExplicitHead, cirun.IntakePathCheckout, cirun.IntakePathWaitHandoff:
			o.Intake = s.IntakePath
		}
		switch s.PurposeSource {
		case "explicit", "policy", "unspecified":
			o.PurposeSource = s.PurposeSource
		}
		break
	}
	if r.QueuePurpose == "required" {
		o.Action = "verify_exact_candidate"
	}
	if r.Live() {
		o.Action = "keep_request_id"
	}
	if r.State == cirun.RequestPending && r.Attempts > 0 {
		o.RetryReason = r.Reason
	}
	return o
}

type queueExplainDocument struct {
	Origin                     *intakeObservation        `json:"intake_observation,omitempty"`
	EnvDifferences             map[string][]string       `json:"retained_env_differences,omitempty"`
	Resolution                 *cirun.QueueResolution    `json:"resolution,omitempty"`
	DrainHistory               []drainObservation        `json:"drain_history,omitempty"`
	Priority                   cirun.PriorityObservation `json:"priority"`
	IdleQueue                  *queueIdleObservation     `json:"idle_queue,omitempty"`
	SupersededBy               string                    `json:"superseded_by,omitempty"`
	RequestID                  string                    `json:"request_id"`
	State                      string                    `json:"state"`
	Reason                     string                    `json:"reason,omitempty"`
	Profile                    string                    `json:"profile"`
	RequestedAt                time.Time                 `json:"requested_at"`
	Attempts                   int                       `json:"attempts"`
	Estimated                  cirun.RequestEstimate     `json:"estimated"`
	LastDrain                  *cirun.DrainAttempt       `json:"last_drain,omitempty"`
	CurrentEligibility         string                    `json:"current_eligibility"`
	CurrentWindow              *queueExplainWindow       `json:"current_window,omitempty"`
	ReplacementRetentionReason string                    `json:"replacement_retention_reason,omitempty"`
	Replacement                cirun.QueueReplacement    `json:"replacement"`
	queueSource
	ExitCode int `json:"exit_code"`
}

// The base order is observational and does not establish current admission.
type queueIdleObservation struct {
	ObservedAt     time.Time `json:"observed_at"`
	Eligible       bool      `json:"record_eligible"`
	EligibleBefore int       `json:"eligible_before"`
}

// This is only a point-in-time schedule observation based on a recorded
// estimate. It is not the queue candidate's eventual admission decision.
type queueExplainWindow struct {
	ReasonGroup    string     `json:"reason_group,omitempty"`
	ObservedAt     time.Time  `json:"observed_at"`
	Status         string     `json:"status"`
	Mode           string     `json:"mode,omitempty"`
	Reason         string     `json:"reason,omitempty"`
	EffectiveLimit string     `json:"effective_limit,omitempty"`
	NextFocusStart *time.Time `json:"next_focus_start,omitempty"`
}

func explainCurrentWindow(r cirun.QueueRequestRecord) *queueExplainWindow {
	if r.State != cirun.RequestPending {
		return nil
	}
	estimate := r.EffectiveEstimate()
	observation := &queueExplainWindow{ObservedAt: queueWindowNow(), Status: "unavailable"}
	if (estimate.Class != "light" && estimate.Class != "heavy") || estimate.WaitTimeout == "" || estimate.Timeout == "" {
		observation.Reason = "estimate_unavailable"
		return observation
	}
	doc := decideQueueWindow(queueWindowRequest{async: true, class: estimate.Class, wait: estimate.WaitTimeout, execution: estimate.Timeout, cores: estimate.Cores})
	if doc.State == cirun.RequestRejected {
		// Config diagnostics may contain private host paths. The window command
		// can be used locally for the complete refusal.
		observation.Reason = doc.Reason
		return observation
	}
	observation.Status = "held"
	if doc.Start {
		observation.Status = "open"
	}
	observation.Mode, observation.Reason = doc.Mode, doc.Reason
	if doc.Host != nil && doc.Host.Error != "" {
		observation.Reason = "host_load_unreadable"
	}
	if observation.Status == "held" {
		observation.ReasonGroup = cirun.QueueReasonGroup(observation.Reason)
	}
	observation.EffectiveLimit, observation.NextFocusStart = doc.EffectiveLimit, doc.NextFocusStart
	return observation
}

// Summarize contiguous groups, including changing measurement strings.
// A span is between observations, never a claim about continuous blocking.
type drainObservation struct {
	Group  string    `json:"group"`
	Count  int       `json:"count"`
	First  time.Time `json:"first_at,omitzero"`
	Last   time.Time `json:"last_at,omitzero"`
	SpanMS *int64    `json:"observed_span_ms,omitempty"`
}

func drainHistory(attempts []cirun.DrainAttempt) []drainObservation {
	var rows []drainObservation
	for _, a := range attempts {
		group := cirun.QueueReasonGroup(a.Reason)
		first := a.At
		if a.Count > 1 {
			first = a.FirstAt
		}
		if len(rows) == 0 || rows[len(rows)-1].Group != group {
			rows = append(rows, drainObservation{Group: group, First: first})
		}
		row := &rows[len(rows)-1]
		if first.IsZero() || first.Before(row.Last) || a.At.Before(first) {
			row.First = time.Time{}
		}
		row.Count += max(a.Count, 1)
		row.Last = a.At
		row.SpanMS = nil
		if row.Count > 1 && !row.First.IsZero() {
			ms := row.Last.Sub(row.First).Milliseconds()
			row.SpanMS = &ms
		}
	}
	return rows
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
	doc := queueExplainDocument{Origin: intakeDetails(r), RequestID: r.ID, State: r.State, Reason: r.Reason, Profile: r.Profile, RequestedAt: r.RequestedAt, Attempts: r.Attempts, Estimated: r.EffectiveEstimate(), CurrentEligibility: "not evaluated"}
	if r.State == cirun.RequestPending {
		doc.EnvDifferences, err = store.DifferingEnvFiles(r)
		if err != nil {
			return err
		}
		path := queueWindowSchedule
		if path == "" {
			path = os.Getenv(cirun.ScheduleEnv)
		}
		if schedule, scheduleErr := cirun.ReadSchedule(path); scheduleErr == nil {
			if records, listErr := store.List(true); listErr == nil {
				now := queueWindowNow()
				before, eligible, found := cirun.IdleQueuePosition(records, r.ID, now.Add(-schedule.RetentionPeriod()), now)
				if found {
					doc.IdleQueue = &queueIdleObservation{ObservedAt: now, Eligible: eligible, EligibleBefore: before}
				}
			}
		}
	}
	doc.Priority = r.PriorityAt(time.Now())
	doc.DrainHistory = drainHistory(r.DrainAttempts)
	doc.CurrentWindow = explainCurrentWindow(r)
	doc.ReplacementRetentionReason = r.ReplacementRetentionReason()
	doc.SupersededBy = r.ReplacementID()
	doc.Replacement, doc.queueSource = r.Replacement(), queueSourceOf(r)
	if len(r.DrainAttempts) > 0 {
		last := r.DrainAttempts[len(r.DrainAttempts)-1]
		// Environment belongs to the full record in queue show, not this summary.
		last.Env = nil
		doc.LastDrain = &last
	}
	text := fmt.Sprintf("request %s: %s profile %s attempts %d estimated class %s", r.ID, r.State, r.Profile, r.Attempts, doc.Estimated.Class)
	text += priorityText(doc.Priority)
	if o := doc.Origin; o != nil {
		text += fmt.Sprintf("\npurpose=%q head=%s base=%s intake=%s purpose_source=%s action=%s", o.Purpose, o.Head, o.Base, o.Intake, o.PurposeSource, o.Action)
		if o.RetryReason != "" {
			text += " retry_reason=" + o.RetryReason
		}
	}
	var history strings.Builder
	for _, row := range doc.DrainHistory {
		fmt.Fprintf(&history, "\nretained drain group %s observations %d", row.Group, row.Count)
		if row.SpanMS != nil {
			fmt.Fprintf(&history, " observed span %dms", *row.SpanMS)
		}
	}
	text += history.String()
	if len(doc.EnvDifferences) > 0 {
		text += fmt.Sprintf("\nretained requests with different env files: %v", doc.EnvDifferences)
	}
	if doc.IdleQueue != nil {
		text += fmt.Sprintf("\nidle base order eligible %t, %d eligible before; snapshot only", doc.IdleQueue.Eligible, doc.IdleQueue.EligibleBefore)
	}
	if r.HasSuccessorLookup() {
		doc.Resolution = store.ResolveSuccessor(queueLookupContext(cmd), id)
		text += "\n" + resolutionText(doc.Resolution)
	}
	if doc.SupersededBy != "" {
		text += "\nreplaced by " + doc.SupersededBy
	}
	if doc.ReplacementRetentionReason != "" {
		text += "\nreplacement retention: " + doc.ReplacementRetentionReason
	}
	text += "\n" + replacementText(doc.Replacement) + "\n" + doc.text()
	if doc.LastDrain == nil {
		text += "\nlast drain decision unobserved"
	} else {
		text += fmt.Sprintf("\nlast drain decision %s at %s: %s", doc.LastDrain.Reason, doc.LastDrain.At.Format(time.RFC3339), doc.LastDrain.Detail)
	}
	if doc.CurrentWindow != nil {
		text += fmt.Sprintf("\ncurrent schedule window %s at %s", doc.CurrentWindow.Status, doc.CurrentWindow.ObservedAt.Format(time.RFC3339))
		if doc.CurrentWindow.Reason != "" {
			text += ": " + doc.CurrentWindow.Reason
		}
	}
	text += "\ncurrent eligibility not evaluated; the schedule observation holds no place; use queue show for the complete record"
	return printRequestDocument(cmd.OutOrStdout(), doc, text, 0)
}

func init() {
	registerCommands(ciQueueCmd, outputJSONDoc, &cobra.Command{
		Use:   "summary",
		Short: "Summarize retained CI queue records",
		Long: `Read the local queue without waiting or starting work. Show pending ages,
purposes, current host gate, estimated classes, profiles, last drain reasons and retained request and finish
counts for the last 24 hours. Use --json for machine-readable output.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return runQueueSummary(cmd) },
	})
	registerCommands(ciQueueCmd, outputJSONDoc, &cobra.Command{
		Use:   "explain <request-id>",
		Short: "Explain a request and observe its current schedule window",
		Long: `Read one retained request and its last drain decision without waiting.
For a pending request, observe the current schedule using its recorded estimate.
This does not reserve resources or evaluate the request's actual eligibility.
Use queue show to inspect the complete record. Supports --json.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error { return runQueueExplain(cmd, args[0]) },
	})
}

// Direct RunE callers can bypass cobra.ExecuteContext.
func queueLookupContext(cmd *cobra.Command) context.Context {
	if ctx := cmd.Context(); ctx != nil {
		return ctx
	}
	return context.Background()
}
