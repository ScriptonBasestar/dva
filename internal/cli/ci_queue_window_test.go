//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
)

// windowSchedule is an example schedule in the ADR-0013 shape, not a copy of
// any host's file: open 02–08, load 08–09 and 16–02, focus 09–16 (KST), grace
// 5s, try_wait 30s.
const windowSchedule = `{
  "version": 1,
  "timezone": "Asia/Seoul",
  "windows": [
    {"start": "02:00", "end": "08:00", "mode": "open"},
    {"start": "08:00", "end": "09:00", "mode": "load"},
    {"start": "09:00", "end": "16:00", "mode": "focus"},
    {"start": "16:00", "end": "02:00", "mode": "load"}
  ],
  "load": {"max_load5_per_cpu": 0.25, "max_swap_used_bytes": 8589934592},
  "grace": "5s",
  "min_wait": "1m",
  "try_wait": "30s",
  "retry_interval": "1m",
  "watchdog_interval": "10s",
  "retention": "168h",
  "max_attempts": 3
}`

const windowPolicy = `{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m"}`

func writeWindowFile(t *testing.T, name, data string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func windowKST(t *testing.T, hhmm string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", "2026-12-07 "+hhmm, loc)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// withWindowSeams fixes the clock and the host sample, and clears the two
// path variables so each case names its own.
func withWindowSeams(t *testing.T, now time.Time, host cirun.HostSample) {
	t.Helper()
	oldNow, oldSample := queueWindowNow, queueWindowSample
	queueWindowNow = func() time.Time { return now }
	queueWindowSample = func() cirun.HostSample { return host }
	t.Cleanup(func() { queueWindowNow, queueWindowSample = oldNow, oldSample })
	for _, name := range []string{cirun.ScheduleEnv, "DVA_RESOURCE_POLICY"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
}

var windowIdleHost = cirun.HostSample{Load5: 0, CPUs: 8, SwapUsed: 0}

func TestQueueWindowDecisions(t *testing.T) {
	schedule := writeWindowFile(t, "schedule.json", windowSchedule)
	policy := writeWindowFile(t, "policy.json", windowPolicy)
	for _, tc := range []struct {
		name      string
		at        string
		class     string
		execution string
		host      cirun.HostSample
		start     bool
		mode      string
		reason    string
	}{
		{"light in the open window", "03:00", "light", "10m", windowIdleHost, true, "open", ""},
		{"light in the focus window", "10:00", "light", "10m", windowIdleHost, true, "focus", ""},
		{"heavy in the focus window", "10:00", "heavy", "10m", windowIdleHost, false, "focus", "heavy work is held in the focus window"},
		{"heavy reaching the next focus", "08:30", "heavy", "1h", windowIdleHost, false, "load", "reaches the focus window"},
		{"loaded host in a load window", "17:00", "light", "10m", cirun.HostSample{Load5: 4, CPUs: 8}, false, "load", "5-minute load per CPU"},
		{"unreadable host", "03:00", "light", "10m", cirun.HostSample{CPUs: 8, Err: errors.New("no loadavg")}, false, "open", "host load unreadable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withWindowSeams(t, windowKST(t, tc.at), tc.host)
			doc := decideQueueWindow(queueWindowRequest{class: tc.class, wait: "5m", execution: tc.execution, schedule: schedule, policy: policy})
			if doc.Start != tc.start || doc.Mode != tc.mode || doc.State != "" || !strings.Contains(doc.Reason, tc.reason) || (tc.start && doc.Reason != "") {
				t.Fatalf("document = %+v", doc)
			}
			wantExit := queueWindowHeld
			if tc.start {
				wantExit = queueWindowStart
			}
			if doc.ExitCode != wantExit {
				t.Fatalf("exit code = %d, want %d", doc.ExitCode, wantExit)
			}
			exec, _ := time.ParseDuration(tc.execution)
			if want := (5*time.Minute + exec + 5*time.Second).String(); doc.EffectiveLimit != want {
				t.Fatalf("effective_limit = %q, want %q", doc.EffectiveLimit, want)
			}
			if doc.NextFocusStart == nil || doc.NextFocusStart.Hour() != 9 || !doc.NextFocusStart.After(windowKST(t, tc.at)) {
				t.Fatalf("next_focus_start = %v", doc.NextFocusStart)
			}
			if doc.Host == nil || doc.Host.CPUs != 8 {
				t.Fatalf("host = %+v", doc.Host)
			}
			if tc.host.Err != nil {
				if doc.Host.Error == "" || doc.Host.Load5 != nil || doc.Host.SwapUsed != nil {
					t.Fatalf("unreadable host = %+v", doc.Host)
				}
			} else if doc.Host.Error != "" || doc.Host.Load5 == nil || *doc.Host.Load5 != tc.host.Load5 || doc.Host.SwapUsed == nil {
				t.Fatalf("host = %+v", doc.Host)
			}
		})
	}
}

func TestQueueWindowRefusals(t *testing.T) {
	schedule := writeWindowFile(t, "schedule.json", windowSchedule)
	policy := writeWindowFile(t, "policy.json", windowPolicy)
	// aging_interval 20s: try_wait 30s is not at most aging - 2s.
	shortAging := writeWindowFile(t, "short.json", strings.Replace(windowPolicy, `"5m"`, `"20s"`, 1))
	badSchedule := writeWindowFile(t, "bad.json", `{"version": 2}`)
	ok := queueWindowRequest{class: "light", wait: "5m", execution: "10m", schedule: schedule, policy: policy}
	for _, tc := range []struct {
		name   string
		mutate func(*queueWindowRequest)
		reason string
	}{
		{"missing class", func(r *queueWindowRequest) { r.class = "" }, cirun.ReasonInvalidRequest},
		{"unknown class", func(r *queueWindowRequest) { r.class = "medium" }, cirun.ReasonInvalidRequest},
		{"bad wait", func(r *queueWindowRequest) { r.wait = "soon" }, cirun.ReasonInvalidRequest},
		{"zero wait", func(r *queueWindowRequest) { r.wait = "0s" }, cirun.ReasonInvalidRequest},
		{"missing execution", func(r *queueWindowRequest) { r.execution = "" }, cirun.ReasonInvalidRequest},
		{"negative execution", func(r *queueWindowRequest) { r.execution = "-1m" }, cirun.ReasonInvalidRequest},
		{"no schedule", func(r *queueWindowRequest) { r.schedule = "" }, cirun.ReasonConfigError},
		{"missing schedule file", func(r *queueWindowRequest) { r.schedule = filepath.Join(t.TempDir(), "none.json") }, cirun.ReasonConfigError},
		{"invalid schedule", func(r *queueWindowRequest) { r.schedule = badSchedule }, cirun.ReasonConfigError},
		{"no policy", func(r *queueWindowRequest) { r.policy = "" }, cirun.ReasonConfigError},
		{"missing policy file", func(r *queueWindowRequest) { r.policy = filepath.Join(t.TempDir(), "none.json") }, cirun.ReasonConfigError},
		{"policy refused by CheckPolicy", func(r *queueWindowRequest) { r.policy = shortAging }, cirun.ReasonConfigError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withWindowSeams(t, windowKST(t, "03:00"), windowIdleHost)
			sampled := false
			queueWindowSample = func() cirun.HostSample { sampled = true; return windowIdleHost }
			req := ok
			tc.mutate(&req)
			doc := decideQueueWindow(req)
			if doc.State != cirun.RequestRejected || doc.Reason != tc.reason || doc.Detail == "" || doc.ExitCode != queueWindowError || doc.Start {
				t.Fatalf("document = %+v, want rejected %s exit 2", doc, tc.reason)
			}
			if doc.Mode != "" || doc.EffectiveLimit != "" || doc.NextFocusStart != nil || doc.Host != nil || sampled {
				t.Fatalf("a refusal carries a decision: %+v (sampled %v)", doc, sampled)
			}
		})
	}
}

// The schedule and policy paths fall back to DVA_CI_SCHEDULE and
// DVA_RESOURCE_POLICY.
func TestQueueWindowPathsFromEnvironment(t *testing.T) {
	withWindowSeams(t, windowKST(t, "03:00"), windowIdleHost)
	t.Setenv(cirun.ScheduleEnv, writeWindowFile(t, "schedule.json", windowSchedule))
	t.Setenv("DVA_RESOURCE_POLICY", writeWindowFile(t, "policy.json", windowPolicy))
	doc := decideQueueWindow(queueWindowRequest{class: "light", wait: "5m", execution: "10m"})
	if !doc.Start || doc.ExitCode != queueWindowStart {
		t.Fatalf("document = %+v", doc)
	}
}

// The command prints one JSON line and ends with the document's exit code
// through requestExit: nil for 0, 6 held, 2 rejected.
func TestQueueWindowCommandDocumentAndExit(t *testing.T) {
	schedule := writeWindowFile(t, "schedule.json", windowSchedule)
	policy := writeWindowFile(t, "policy.json", windowPolicy)
	oldJSON := jsonOutput
	oldFlags := []string{queueWindowClass, queueWindowWait, queueWindowExecution, queueWindowSchedule, queueWindowPolicy}
	t.Cleanup(func() {
		jsonOutput = oldJSON
		queueWindowClass, queueWindowWait, queueWindowExecution, queueWindowSchedule, queueWindowPolicy = oldFlags[0], oldFlags[1], oldFlags[2], oldFlags[3], oldFlags[4]
		output.ResetStdoutDocument()
	})
	jsonOutput = true
	for _, tc := range []struct {
		name, at, class string
		code            int
	}{
		{"start", "03:00", "light", 0},
		{"held", "10:00", "heavy", 6},
		{"rejected", "03:00", "medium", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withWindowSeams(t, windowKST(t, tc.at), windowIdleHost)
			output.ResetStdoutDocument()
			queueWindowClass, queueWindowWait, queueWindowExecution, queueWindowSchedule, queueWindowPolicy = tc.class, "5m", "10m", schedule, policy
			var err error
			data := captureStdout(t, func() { err = runQueueWindow(ciQueueCmd) })
			if tc.code == 0 {
				if err != nil {
					t.Fatalf("start returned %v", err)
				}
			} else if exit, ok := errors.AsType[*requestExit](err); !ok || exit.code != tc.code {
				t.Fatalf("error = %v, want requestExit %d", err, tc.code)
			}
			if strings.Count(strings.TrimSpace(data), "\n") != 0 {
				t.Fatalf("not one line: %q", data)
			}
			var doc map[string]any
			if err := json.Unmarshal([]byte(data), &doc); err != nil {
				t.Fatalf("document %q: %v", data, err)
			}
			if doc["exit_code"] != float64(tc.code) {
				t.Fatalf("exit_code in %q", data)
			}
			if _, ok := doc["next_focus_start"]; !ok {
				t.Fatalf("next_focus_start missing from %q", data)
			}
			if tc.code != 2 {
				for _, key := range []string{"start", "mode", "effective_limit", "host"} {
					if _, ok := doc[key]; !ok {
						t.Fatalf("%s missing from %q", key, data)
					}
				}
			}
		})
	}
}

// Durations whose effective limit overflows the largest time.Duration are
// refused by the command with exit 2, not wrapped to a negative limit.
func TestQueueWindowCommandDurationOverflowExits2(t *testing.T) {
	schedule := writeWindowFile(t, "schedule.json", windowSchedule)
	policy := writeWindowFile(t, "policy.json", windowPolicy)
	oldJSON := jsonOutput
	oldFlags := []string{queueWindowClass, queueWindowWait, queueWindowExecution, queueWindowSchedule, queueWindowPolicy}
	t.Cleanup(func() {
		jsonOutput = oldJSON
		queueWindowClass, queueWindowWait, queueWindowExecution, queueWindowSchedule, queueWindowPolicy = oldFlags[0], oldFlags[1], oldFlags[2], oldFlags[3], oldFlags[4]
		output.ResetStdoutDocument()
	})
	jsonOutput = true
	withWindowSeams(t, windowKST(t, "03:00"), windowIdleHost)
	output.ResetStdoutDocument()
	// Each term fits a time.Duration; their sum with the grace does not.
	queueWindowClass, queueWindowWait, queueWindowExecution, queueWindowSchedule, queueWindowPolicy = "light", "2000000h", "2000000h", schedule, policy
	var err error
	data := captureStdout(t, func() { err = runQueueWindow(ciQueueCmd) })
	if exit, ok := errors.AsType[*requestExit](err); !ok || exit.code != queueWindowError {
		t.Fatalf("error = %v, want requestExit %d", err, queueWindowError)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(data), &doc); err != nil {
		t.Fatalf("document %q: %v", data, err)
	}
	detail, _ := doc["detail"].(string)
	if doc["exit_code"] != float64(2) || doc["reason"] != cirun.ReasonConfigError || !strings.Contains(detail, "overflows") {
		t.Fatalf("document %q", data)
	}
}

// window is a subcommand of dva ci queue and declares the resource run
// duration flags with the same names.
func TestQueueWindowRegistered(t *testing.T) {
	cmd, _, err := ciCmd.Find([]string{"queue", "window"})
	if err != nil || cmd.Name() != "window" {
		t.Fatalf("dva ci queue window not registered: %v", err)
	}
	for _, name := range []string{"class", "wait-timeout", "execution-timeout", "schedule", "policy"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("--%s missing", name)
		}
	}
	if got := cmd.Flags().Lookup("wait-timeout").DefValue; got != "5m" {
		t.Errorf("--wait-timeout default %q, want dva resource run's 5m", got)
	}
}
