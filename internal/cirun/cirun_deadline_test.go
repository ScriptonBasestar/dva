package cirun

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

func TestProfileEndToEndDeadlineKeepsEarlierCallerLimit(t *testing.T) {
	start := time.Now()
	value := start.Add(time.Minute).UTC().Format(time.RFC3339Nano)
	setExternalDeadline(t, value)
	opts := Options{StartedAt: start, Env: os.Environ(), Profile: config.CIProfile{EndToEndTimeout: "2m"}}
	ctx, cancel, err := BindDeadline(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if got := deadline.FromContext(ctx); got == nil || got.Value != value {
		t.Fatalf("caller deadline was not preserved: %#v", got)
	}

	opts.Profile.EndToEndTimeout = "30s"
	ctx, cancel, err = BindDeadline(context.Background(), &opts)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	got := deadline.FromContext(ctx)
	if got == nil || got.SourceName() != deadline.ProfileSource || !got.At.Equal(start.Add(30*time.Second)) {
		t.Fatalf("profile deadline = %#v", got)
	}
	if !strings.Contains(strings.Join(opts.Env, "\n"), deadline.Env+"="+got.Value) {
		t.Fatal("profile deadline was not propagated to children")
	}
	report := externalDeadlineReport(ctx, nil)
	if report.ProfileTimeout != "30s" || report.Budget != "" {
		t.Fatalf("profile deadline receipt = %#v", report)
	}
	child, childCancel, err := BindDeadline(ctx, &opts)
	if err != nil {
		t.Fatal(err)
	}
	defer childCancel()
	if deadline.FromContext(child) != got {
		t.Fatal("re-binding replaced the existing deadline")
	}
}

func TestRunRefusesExpiredExternalDeadlineBeforeStarting(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano))
	root, state := t.TempDir(), t.TempDir()
	r, err := Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(config.CIStep{Name: "never", Run: "touch executed"})})
	if _, ok := errors.AsType[*deadline.ExpiredError](err); !ok {
		t.Fatalf("Run error = %v, want *deadline.ExpiredError", err)
	}
	if !strings.Contains(err.Error(), deadline.Env) || r.ID != "" || len(r.Steps) != 0 {
		t.Fatalf("refusal must name %s and start nothing: report=%#v err=%v", deadline.Env, r, err)
	}
	if _, statErr := os.Stat(filepath.Join(root, "executed")); !os.IsNotExist(statErr) {
		t.Fatal("expired DVA_DEADLINE still ran a step")
	}
	if entries, _ := os.ReadDir(state); len(entries) != 0 {
		t.Fatalf("expired DVA_DEADLINE left state behind: %v", entries)
	}
}

func TestRunRefusesInvalidExternalDeadline(t *testing.T) {
	setExternalDeadline(t, "in five minutes")
	root, state := t.TempDir(), t.TempDir()
	_, err := Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(config.CIStep{Name: "never", Run: "touch executed"})})
	if _, ok := errors.AsType[*deadline.InvalidError](err); !ok {
		t.Fatalf("Run error = %v, want *deadline.InvalidError", err)
	}
}

func TestExternalDeadlineShortensStepAndIsReportedBinding(t *testing.T) {
	value := time.Now().Add(400 * time.Millisecond).UTC().Format(time.RFC3339Nano)
	setExternalDeadline(t, value)
	root, state := t.TempDir(), t.TempDir()
	started := time.Now()
	r, err := Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(config.CIStep{Name: "slow", Run: `printf %s "$DVA_DEADLINE" > seen; sleep 30`, Timeout: "4s"})})
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("run took %v: DVA_DEADLINE did not shorten the 4s step budget", elapsed)
	}
	if err == nil || len(r.Steps) != 1 || r.Steps[0].Status != "timed_out" {
		t.Fatalf("report=%#v err=%v", r, err)
	}
	if !strings.Contains(r.Steps[0].Error, "binding limit") || !strings.Contains(r.Steps[0].Error, deadline.Env) {
		t.Fatalf("step error %q does not name DVA_DEADLINE as the binding limit", r.Steps[0].Error)
	}
	if r.Steps[0].ExternalDeadline != value {
		t.Fatalf("step receipt external_deadline = %q, want %q", r.Steps[0].ExternalDeadline, value)
	}
	if r.ExternalDeadline == nil || !r.ExternalDeadline.Binding || r.ExternalDeadline.Value != value {
		t.Fatalf("run receipt external_deadline = %#v", r.ExternalDeadline)
	}
	if seen, _ := os.ReadFile(filepath.Join(root, "seen")); string(seen) != value {
		t.Fatalf("step saw DVA_DEADLINE=%q, want the caller's %q", seen, value)
	}
	// The receipt wire format carries the record.
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.ExternalDeadline == nil || !back.ExternalDeadline.Binding || back.Steps[0].ExternalDeadline != value {
		t.Fatalf("receipt round trip lost external_deadline: %s", b)
	}
}

func TestExternalDeadlineNeverLengthensStepTimeout(t *testing.T) {
	setExternalDeadline(t, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	root, state := t.TempDir(), t.TempDir()
	r, err := Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(config.CIStep{Name: "slow", Run: "sleep 5", Timeout: "50ms"})})
	if err == nil || r.Steps[0].Status != "timed_out" {
		t.Fatalf("report=%#v err=%v", r, err)
	}
	if strings.Contains(r.Steps[0].Error, deadline.Env) {
		t.Fatalf("step timeout was binding, but the error names DVA_DEADLINE: %q", r.Steps[0].Error)
	}
	if r.ExternalDeadline == nil || r.ExternalDeadline.Binding {
		t.Fatalf("run receipt external_deadline = %#v, want recorded and not binding", r.ExternalDeadline)
	}
}

func TestWithGrantDeadlineKeepsEarlierLimit(t *testing.T) {
	at := time.Now().Add(time.Hour)
	d := &deadline.Deadline{At: at, Value: "v"}
	ctx, cancel := d.Bound(context.Background())
	defer cancel()
	for _, tc := range []struct {
		name  string
		grant time.Time
		want  time.Time
	}{
		{"earlier grant applies", at.Add(-time.Minute), at.Add(-time.Minute)},
		{"later grant cannot lengthen", at.Add(time.Minute), at},
		{"tie keeps DVA_DEADLINE as cause", at, at},
	} {
		got, gotCancel := withGrantDeadline(ctx, tc.grant)
		limit, _ := got.Deadline()
		gotCancel()
		if !limit.Equal(tc.want) {
			t.Fatalf("%s: deadline = %v, want %v", tc.name, limit, tc.want)
		}
	}
}

func TestRelativeTimeBudgetBecomesInheritedDeadline(t *testing.T) {
	// t.Setenv registers the restore; the unset leaves DVA_DEADLINE for the
	// budget conversion to export, and cleanup removes what it exported.
	t.Setenv(deadline.Env, "")
	os.Unsetenv(deadline.Env)
	t.Setenv(deadline.BudgetEnv, "1")
	root, state := t.TempDir(), t.TempDir()
	step := config.CIStep{Name: "slow", Run: `printf '%s|%s' "$DVA_DEADLINE" "${DVA_TIME_BUDGET_SECONDS-unset}" > seen; sleep 30`, Timeout: "4s"}
	r, err := Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(step)})
	if err == nil || len(r.Steps) != 1 || r.Steps[0].Status != "timed_out" {
		t.Fatalf("report=%#v err=%v", r, err)
	}
	if !strings.Contains(r.Steps[0].Error, deadline.BudgetEnv+"=1") {
		t.Fatalf("step error %q does not name the relative budget as the binding limit", r.Steps[0].Error)
	}
	got := r.ExternalDeadline
	if got == nil || !got.Binding || got.Source != deadline.BudgetSource || got.Budget != "1" {
		t.Fatalf("run receipt external_deadline = %#v, want the binding relative budget", got)
	}
	if _, left := os.LookupEnv(deadline.BudgetEnv); left {
		t.Fatal("the relative budget stayed in the environment; a nested dva would restart the clock")
	}
	seen, _ := os.ReadFile(filepath.Join(root, "seen"))
	if string(seen) != got.Value+"|unset" {
		t.Fatalf("step saw %q, want %q", seen, got.Value+"|unset")
	}
}

// setExternalDeadline sets DVA_DEADLINE and clears DVA_TIME_BUDGET_SECONDS, so
// a budget exported by whoever runs the tests cannot shorten the value under
// test. Cleanup restores both.
func setExternalDeadline(t *testing.T, value string) {
	t.Helper()
	t.Setenv(deadline.BudgetEnv, "")
	os.Unsetenv(deadline.BudgetEnv)
	t.Setenv(deadline.Env, value)
}
