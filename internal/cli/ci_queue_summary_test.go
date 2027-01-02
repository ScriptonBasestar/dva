//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
)

func TestDrainHistoryGroupsConsecutiveSamplesOnly(t *testing.T) {
	at := time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
	rows := drainHistory([]cirun.DrainAttempt{
		{FirstAt: at, At: at.Add(time.Minute), Count: 3, Reason: "swap used 18"},
		{At: at.Add(2 * time.Minute), Reason: "swap used 19"},
		{At: at.Add(3 * time.Minute), Reason: "5-minute load per CPU 2.5"},
		{At: at.Add(4 * time.Minute), Count: 5, Reason: "swap used 20"},
		{At: at.Add(5 * time.Minute), Reason: "swap used 21"},
		{FirstAt: at.Add(6 * time.Minute), At: at.Add(7 * time.Minute), Count: 2, Reason: "debounce"},
		{At: at.Add(8 * time.Minute), Reason: "debounce /private/host"},
	})
	if len(rows) != 5 || rows[0].Group != "swap_limit" || rows[0].Count != 4 ||
		rows[0].SpanMS == nil || *rows[0].SpanMS != 120000 || rows[1].Group != "load" ||
		rows[1].SpanMS != nil || rows[2].Count != 6 || rows[2].SpanMS != nil ||
		rows[3].Group != "debounce" || rows[3].Count != 2 || rows[3].SpanMS == nil ||
		*rows[3].SpanMS != 60000 || rows[4].Group != "other" {
		t.Fatalf("unexpected drain history: %+v", rows)
	}
}

func TestQueueSummaryRetainedCountsAndAge(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	records := []cirun.QueueRequestRecord{
		{State: cirun.RequestPending, Profile: "dev", RequestedAt: now.Add(-time.Hour), Estimate: cirun.RequestEstimate{Class: "light"}},
		{State: cirun.RequestPending, Profile: "dev", RequestedAt: now.Add(-3 * time.Hour), Estimate: cirun.RequestEstimate{Class: "light"}, DrainEstimate: &cirun.RequestEstimate{Class: "heavy"}, DrainAttempts: []cirun.DrainAttempt{{Reason: "swap used 13600000000 bytes is not below 12000000000"}}},
		{State: cirun.RequestPending, Profile: "full", RequestedAt: now.Add(time.Minute)},
		{State: cirun.RequestRunning, RequestedAt: now.Add(-25 * time.Hour)},
		{State: cirun.RequestFail, RequestedAt: now.Add(-25 * time.Hour), FinishedAt: now.Add(-time.Hour)},
	}
	d := queueSummary(records, now)
	if d.Pending != 3 || d.Running != 1 || d.RetainedRequested24h != 2 || d.RetainedFinished24h != 1 {
		t.Fatalf("counts: %+v", d)
	}
	if d.PendingClasses["light"] != 1 || d.PendingClasses["heavy"] != 1 || d.PendingClasses["unknown"] != 1 || d.PendingLastReasons["unobserved"] != 2 || d.PendingLastReasons["swap_limit"] != 1 {
		t.Fatalf("class/reason: %+v", d)
	}
	if d.PendingAgeSamples != 2 || d.PendingAgeUnknown != 1 || *d.PendingAgeP50Seconds != 3600 || *d.PendingAgeP95Seconds != 10800 || *d.OldestAgeSeconds != 10800 {
		t.Fatalf("age: %+v", d)
	}
	empty := queueSummary(nil, now)
	if empty.OldestAgeSeconds != nil || empty.PendingAgeP50Seconds != nil || empty.PendingAgeP95Seconds != nil {
		t.Fatalf("empty age must be unknown: %+v", empty)
	}
}

func TestQueueSummaryBacklogWarnings(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	old := cirun.QueueRequestRecord{State: cirun.RequestPending, Profile: "full", RequestedAt: now.Add(-24 * time.Hour), DrainAttempts: []cirun.DrainAttempt{{Reason: "heavy work is held in the focus window"}}}
	unknown := cirun.QueueRequestRecord{State: cirun.RequestPending, Profile: "dev"}
	newRequest := cirun.QueueRequestRecord{State: cirun.RequestPending, Profile: "dev", RequestedAt: now.Add(-time.Minute)}
	finished := cirun.QueueRequestRecord{State: cirun.RequestFail, RequestedAt: now.Add(-48 * time.Hour), FinishedAt: now.Add(-time.Hour)}
	d := queueSummary([]cirun.QueueRequestRecord{old, unknown, newRequest, finished}, now)
	if d.PendingAgeBuckets["24h_or_more"] != 1 || d.PendingAgeBuckets["under_1h"] != 1 || d.PendingAgeBuckets["unknown"] != 1 || d.DelayedProfiles["full"].Count != 1 {
		t.Fatalf("buckets and profiles: %+v", d)
	}
	if d.RecentActivity != "observed" || len(d.Warnings) != 2 || d.Warnings[0] != "pending_24h_or_more" || d.Warnings[1] != "retained_requests_exceed_finishes_24h" {
		t.Fatalf("warnings: %+v", d)
	}
	noActivity := queueSummary([]cirun.QueueRequestRecord{{State: cirun.RequestPending, Profile: "full", RequestedAt: now.Add(-25 * time.Hour)}}, now)
	if noActivity.RecentActivity != "none_observed" || len(noActivity.Warnings) != 2 || noActivity.Warnings[1] != "no_retained_activity_24h" {
		t.Fatalf("no activity: %+v", noActivity)
	}
	empty := queueSummary(nil, now)
	if empty.RecentActivity != "none_observed" || len(empty.Warnings) != 0 {
		t.Fatalf("empty queue must not warn: %+v", empty)
	}
	noBacklog := queueSummary([]cirun.QueueRequestRecord{{State: cirun.RequestRunning, RequestedAt: now.Add(-time.Minute)}}, now)
	if len(noBacklog.Warnings) != 0 {
		t.Fatalf("no backlog must not warn: %+v", noBacklog)
	}
}

func TestQueueSummaryGuidance(t *testing.T) {
	now := time.Now()
	pending := cirun.QueueRequestRecord{State: cirun.RequestPending, RequestedAt: now.Add(-time.Hour)}
	cancelled := cirun.QueueRequestRecord{State: cirun.RequestCancelled, FinishedAt: now}
	doc := queueSummary([]cirun.QueueRequestRecord{pending, cancelled}, now)
	if len(doc.Guidance) != 1 || !strings.Contains(doc.Guidance[0], "No first claims") || doc.Flow.Last.Cancelled != 1 {
		t.Fatalf("cancellations masked stalled work: %+v", doc)
	}
	for _, r := range []cirun.QueueRequestRecord{
		{State: cirun.RequestRunning},
		{State: cirun.RequestCancelled, FirstClaimedAt: now},
		{State: cirun.RequestPass, FinishedAt: now},
		{State: cirun.RequestFail, FinishedAt: now},
	} {
		if got := queueSummary([]cirun.QueueRequestRecord{pending, r}, now); len(got.Guidance) != 0 {
			t.Fatalf("unexpected guidance with activity: %v", got.Guidance)
		}
	}
	pending.RequestedAt = now.Add(-59 * time.Minute)
	if got := queueSummary([]cirun.QueueRequestRecord{pending}, now); len(got.Guidance) != 0 {
		t.Fatalf("premature guidance: %v", got.Guidance)
	}
	doc.OptionalRetention = map[string]int{"base_mismatch": 2, "not_ancestor": 1, "series_mismatch": 1, "environment_mismatch": 1}
	if hints := doc.guidance(); len(hints) != 4 || !strings.Contains(hints[1], "queue_base_independent") {
		t.Fatalf("missing or duplicate hints: %v", hints)
	}
}

func TestQueueSummaryAndExplainReadOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "requests")
	stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }, cirun.IntakeResult{})
	cmd := &cobra.Command{Use: "queue"}
	var err error
	data := captureStdout(t, func() { err = runQueueSummary(cmd) })
	if err != nil || decodeDocument(t, data)["pending"] != 0.0 {
		t.Fatalf("empty summary %s: %v", data, err)
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("summary created a store: %v", err)
	}
	output.ResetStdoutDocument()
	data = captureStdout(t, func() { err = runQueueExplain(cmd, testRequestID) })
	if exitCodeOf(t, err) != 2 || decodeDocument(t, data)["reason"] != "unknown_request" {
		t.Fatalf("unknown request %s: %v", data, err)
	}
	at := time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC)
	writeStoreRecord(t, dir, cirun.QueueRequestRecord{Version: 1, ID: testRequestID, Key: "k", Profile: "dev", Head: strings.Repeat("a", 40), Top: "/r", RelPath: ".", RequestedAt: at, State: cirun.RequestPending, DrainAttempts: []cirun.DrainAttempt{{At: at, Reason: "held", Env: map[string]string{"HOME": "/private"}}}})
	output.ResetStdoutDocument()
	data = captureStdout(t, func() { err = runQueueExplain(cmd, testRequestID) })
	doc := decodeDocument(t, data)
	if doc["drain_history"].([]any)[0].(map[string]any)["group"] != "other" {
		t.Fatalf("missing drain history: %s", data)
	}
	if err != nil || doc["current_eligibility"] != "not evaluated" || doc["replacement_retention_reason"] != "join_history_unknown" || doc["last_drain"].(map[string]any)["reason"] != "held" || strings.Contains(data, "/private") {
		t.Fatalf("explain %s: %v", data, err)
	}
	jsonOutput = false
	var human bytes.Buffer
	cmd.SetOut(&human)
	if err = runQueueExplain(cmd, testRequestID); err != nil || !strings.Contains(human.String(), "replacement retention: join_history_unknown") {
		t.Fatalf("human explain %s: %v", human.String(), err)
	}
}

func TestQueueExplainObservesWindowWithoutChangingRequest(t *testing.T) {
	isolateSummaryClaims(t)
	at := windowKST(t, "17:00")
	withWindowSeams(t, at, cirun.HostSample{CPUs: 8, Load5: 4})
	t.Setenv(cirun.ScheduleEnv, writeWindowFile(t, "schedule.json", windowSchedule))
	t.Setenv("DVA_RESOURCE_POLICY", writeWindowFile(t, "policy.json", windowPolicy))
	dir := filepath.Join(t.TempDir(), "requests")
	stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }, cirun.IntakeResult{})
	record := cirun.QueueRequestRecord{Version: 1, ID: testRequestID, Key: "k", Profile: "dev", Head: strings.Repeat("a", 40), Top: "/r", RelPath: ".", RequestedAt: at.Add(-time.Hour), State: cirun.RequestPending,
		Estimate:      cirun.RequestEstimate{Class: "heavy", WaitTimeout: "5m", Timeout: "10m"},
		DrainAttempts: []cirun.DrainAttempt{{At: at.Add(-time.Hour), Reason: "focus"}}}
	writeStoreRecord(t, dir, record)
	store := cirun.RequestStore{Dir: dir}
	before, err := store.Get(testRequestID)
	if err != nil {
		t.Fatal(err)
	}
	output.ResetStdoutDocument()
	var summaryErr error
	summaryCmd := &cobra.Command{Use: "queue"}
	summaryCmd.SetContext(t.Context())
	summary := captureStdout(t, func() { summaryErr = runQueueSummary(summaryCmd) })
	view := decodeDocument(t, summary)
	if summaryErr != nil || view["current_host_gate"].(map[string]any)["reason"] != "load" || view["pending_last_drain_reasons"].(map[string]any)[cirun.QueueReasonGroup("focus")] != 1.0 {
		t.Fatalf("summary history and current host: %s %v", summary, summaryErr)
	}
	output.ResetStdoutDocument()
	var runErr error
	data := captureStdout(t, func() { runErr = runQueueExplain(&cobra.Command{Use: "queue"}, testRequestID) })
	doc := decodeDocument(t, data)
	window, ok := doc["current_window"].(map[string]any)
	if runErr != nil || !ok || window["status"] != "held" || window["mode"] != "load" || !strings.Contains(window["reason"].(string), "load") || doc["current_eligibility"] != "not evaluated" || doc["last_drain"].(map[string]any)["reason"] != "focus" {
		t.Fatalf("explain %s: %v", data, runErr)
	}
	if window["reason_group"] != "load" || window["observed_at"] != at.Format(time.RFC3339) || window["effective_limit"] == "" {
		t.Fatalf("missing observation time or limit: %s", data)
	}
	idle, ok := doc["idle_queue"].(map[string]any)
	if !ok || idle["record_eligible"] != false || idle["eligible_before"] != float64(0) || idle["observed_at"] != at.Format(time.RFC3339) {
		t.Fatalf("missing observational idle order: %s", data)
	}
	after, err := store.Get(testRequestID)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("explain changed request: %v", err)
	}
}

func TestQueueExplainWindowUnavailableAndPrivate(t *testing.T) {
	at := windowKST(t, "17:00")
	withWindowSeams(t, at, cirun.HostSample{CPUs: 8, Err: errors.New("private host error")})
	r := cirun.QueueRequestRecord{State: cirun.RequestPending}
	if got := explainCurrentWindow(r); got.Status != "unavailable" || got.Reason != "estimate_unavailable" || got.ReasonGroup != "" {
		t.Fatalf("unknown estimate: %+v", got)
	}
	r.Estimate = cirun.RequestEstimate{Class: "heavy", WaitTimeout: "5m", Timeout: "10m"}
	if got := explainCurrentWindow(r); got.Status != "unavailable" || got.Reason != cirun.ReasonConfigError {
		t.Fatalf("missing schedule: %+v", got)
	}
	t.Setenv(cirun.ScheduleEnv, writeWindowFile(t, "schedule.json", windowSchedule))
	t.Setenv("DVA_RESOURCE_POLICY", writeWindowFile(t, "policy.json", windowPolicy))
	if got := explainCurrentWindow(r); got.Status != "held" || got.Reason != "host_load_unreadable" || got.ReasonGroup != "other" {
		t.Fatalf("private host error: %+v", got)
	}
	queueWindowSample = func() cirun.HostSample { return cirun.HostSample{CPUs: 8, SwapUsed: 1 << 40} }
	if got := explainCurrentWindow(r); got.Status != "held" || got.Mode != "load" || got.ReasonGroup != "swap_limit" {
		t.Fatalf("window mode is not a hold reason: %+v", got)
	}
	queueWindowSample = func() cirun.HostSample { return windowIdleHost }
	if got := explainCurrentWindow(r); got.Status != "open" || got.Mode != "load" || got.Reason != "" || got.ReasonGroup != "" {
		t.Fatalf("open window: %+v", got)
	}
	r.State = cirun.RequestPass
	if got := explainCurrentWindow(r); got != nil {
		t.Fatalf("finished request has a window: %+v", got)
	}
}

func TestQueueSummaryRetriesAndReplacementOutcomes(t *testing.T) {
	now := time.Now()
	old := now.Add(-25 * time.Hour)
	records := []cirun.QueueRequestRecord{
		{ID: "a", State: cirun.RequestCancelled, Reason: "superseded", CancelDetail: "replaced by 20261215T000000Z-0000000b"},
		{ID: "20261215T000000Z-0000000b", State: cirun.RequestCancelled, Reason: "superseded", SupersededBy: "20261215T000000Z-0000000c"},
		{ID: "20261215T000000Z-0000000c", State: cirun.RequestFail, Attempts: 1},
		{ID: "d", State: cirun.RequestCancelled, Reason: "superseded", SupersededBy: "20261215T000000Z-00000000"},
		{ID: "20261215T000000Z-0000000e", State: cirun.RequestCancelled, Reason: "superseded", SupersededBy: "20261215T000000Z-0000000f"},
		{ID: "20261215T000000Z-0000000f", State: cirun.RequestCancelled, Reason: "superseded", SupersededBy: "20261215T000000Z-0000000e"},
		{ID: "f", State: cirun.RequestCancelled, Reason: "cancelled_by_owner", CancelDetail: "replaced by 20261215T000000Z-0000000c"},
		{ID: "g", State: cirun.RequestPending, Profile: "dev", Attempts: 2, Reason: "timed_out", RequestedAt: old, RetryQueuedAt: now, DrainAttempts: []cirun.DrainAttempt{{Reason: "heavy work is held in the focus window"}}},
		{ID: "h", State: cirun.RequestPending, Profile: "dev", Attempts: 1, Reason: "run_error", RequestedAt: now},
		{ID: "i", State: cirun.RequestPending, Profile: "dev", RequestedAt: old},
	}
	doc := queueSummary(records, now)
	if doc.PendingRetries != (queueRetryCounts{Total: 2, TimedOut: 1}) || doc.DelayedProfiles["dev"].Retries != (queueRetryCounts{Total: 1, TimedOut: 1}) || doc.PendingLastReasons["focus"] != 1 {
		t.Fatalf("pending retry history: %+v", doc)
	}
	if got := doc.ReplacementStates; len(got) != 2 || got["fail"] != 2 || got["unresolved"] != 3 {
		t.Fatalf("replacement states: %v", got)
	}
}

func TestQueueSummaryPurposesAndHostGate(t *testing.T) {
	isolateSummaryClaims(t)
	at := windowKST(t, "17:00")
	withWindowSeams(t, at, cirun.HostSample{CPUs: 8, Load5: 4})
	t.Setenv(cirun.ScheduleEnv, writeWindowFile(t, "schedule.json", windowSchedule))
	t.Setenv("DVA_RESOURCE_POLICY", writeWindowFile(t, "policy.json", windowPolicy))
	var records []cirun.QueueRequestRecord
	for _, purpose := range []string{"", "user", "required", "optional"} {
		records = append(records, cirun.QueueRequestRecord{State: cirun.RequestPending, QueueIntent: cirun.QueueIntent{QueuePurpose: purpose}})
	}
	records = append(records, cirun.QueueRequestRecord{State: cirun.RequestRunning})
	d := queueSummary(records, at)
	want := map[string]int{"unknown": 1, "user": 1, "required": 1, "optional": 1}
	if !reflect.DeepEqual(d.PendingPurposes, want) {
		t.Fatalf("purposes: %v", d.PendingPurposes)
	}
	g := observeQueueHost(t.Context(), records)
	if g.Status != "held" || g.Mode != "load" || g.Reason != "load" || !g.ObservedAt.Equal(at) {
		t.Fatalf("current host: %+v", g)
	}
	if g.Projection == nil || g.Projection.Classes["unknown"].Outcomes["unknown"] != 4 {
		t.Fatalf("missing projection: %+v", g)
	}
	queueWindowNow = func() time.Time { return windowKST(t, "12:00") }
	queueWindowSample = func() cirun.HostSample { return cirun.HostSample{CPUs: 8} }
	if g = observeQueueHost(t.Context(), records); g.Status != "open" || g.Mode != "focus" || g.Projection != nil {
		t.Fatalf("focus constrains heavy requests, not the whole host: %+v", g)
	}
	queueWindowSample = func() cirun.HostSample { return cirun.HostSample{Err: errors.New("/private/probe")} }
	if g = observeQueueHost(t.Context(), records); g.Status != "unavailable" || g.Reason != "host_load_unreadable" {
		t.Fatalf("probe failure: %+v", g)
	}
	t.Setenv(cirun.ScheduleEnv, "/private/missing-schedule")
	if g = observeQueueHost(t.Context(), records); g.Status != "unavailable" || g.Reason != cirun.ReasonConfigError {
		t.Fatalf("config failure: %+v", g)
	}
}

func TestQueueSummaryShortLightRequiresPressureSample(t *testing.T) {
	isolateSummaryClaims(t)
	at := windowKST(t, "17:00")
	withWindowSeams(t, at, cirun.HostSample{CPUs: 8, Load5: 4})
	t.Setenv(cirun.ScheduleEnv, writeWindowFile(t, "schedule.json", windowSchedule))
	t.Setenv("DVA_RESOURCE_POLICY", writeWindowFile(t, "policy.json", windowPolicy))
	r := cirun.QueueRequestRecord{State: cirun.RequestPending, Estimate: cirun.RequestEstimate{Class: "light", WaitTimeout: "1m", Timeout: "10s"}}
	g := observeQueueHost(t.Context(), []cirun.QueueRequestRecord{r})
	if g.Status != "held" || g.Classes["light"].Status != "held" || g.Classes["heavy"].Status != "held" {
		t.Fatalf("missing pressure sample: %+v", g)
	}
	if got := explainCurrentWindow(r); got.Status != "held" || !strings.Contains(got.Reason, "pressure probe unavailable") {
		t.Fatalf("explain: %+v", got)
	}
	r.Estimate.Cores = 2
	if got := explainCurrentWindow(r); got.Status != "held" || got.ReasonGroup != "load" {
		t.Fatalf("multiple cores: %+v", got)
	}
}

func isolateSummaryClaims(t *testing.T) {
	t.Helper()
	old := resourceStateDirectory
	dir := filepath.Join(t.TempDir(), "absent")
	resourceStateDirectory = func() (string, error) { return dir, nil }
	t.Cleanup(func() { resourceStateDirectory = old })
}
