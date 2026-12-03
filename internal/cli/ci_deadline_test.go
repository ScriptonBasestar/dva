package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

func TestCIExternalDeadlinePreviewRecordsBudgetSource(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	shared := map[string]string{"timeout": "builtin"}
	setExternalDeadline(t, "2026-11-28T18:05:00+09:00") // 09:05Z
	profile := config.CIProfile{Timeout: "10m", BudgetSources: shared}
	got, err := ciExternalDeadlinePreview(&profile, now, now)
	if err != nil {
		t.Fatal(err)
	}
	if profile.BudgetSources["deadline"] != deadline.Source || profile.BudgetSources["timeout"] != "builtin" {
		t.Fatalf("budget_sources = %#v", profile.BudgetSources)
	}
	if _, mutated := shared["deadline"]; mutated {
		t.Fatal("preview mutated the resolved profile's shared budget_sources map")
	}
	if got.Canonical != "2026-11-28T09:05:00Z" || got.Remaining != "5m0s" || got.Expired || !got.Binding {
		t.Fatalf("preview = %+v, want binding 5m remaining", got)
	}

	// A profile timeout shorter than DVA_DEADLINE stays the binding limit.
	profile = config.CIProfile{Timeout: "1m"}
	if got, err = ciExternalDeadlinePreview(&profile, now, now); err != nil || got.Binding {
		t.Fatalf("shorter profile timeout: preview = %+v, %v", got, err)
	}

	// Expired is shown, not refused: a dry run starts nothing.
	if got, err = ciExternalDeadlinePreview(&profile, now.Add(time.Hour), now); err != nil || !got.Expired || got.Remaining != "0s" {
		t.Fatalf("expired: preview = %+v, %v", got, err)
	}
}

func TestCIExternalDeadlinePreviewRejectsInvalidValue(t *testing.T) {
	setExternalDeadline(t, "soon")
	profile := config.CIProfile{Timeout: "10m"}
	if _, err := ciExternalDeadlinePreview(&profile, time.Now(), time.Now()); err == nil {
		t.Fatal("an unparseable DVA_DEADLINE must fail the dry run")
	}
	if _, ok := profile.BudgetSources["deadline"]; ok {
		t.Fatal("invalid DVA_DEADLINE was recorded as a budget source")
	}
}

func TestCIExternalDeadlinePreviewNamesRelativeBudget(t *testing.T) {
	t.Setenv(deadline.Env, "")
	os.Unsetenv(deadline.Env)
	t.Setenv(deadline.BudgetEnv, "120")
	profile := config.CIProfile{Timeout: "10m"}
	got, err := ciExternalDeadlinePreview(&profile, time.Now(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if profile.BudgetSources["deadline"] != deadline.BudgetSource || got.Source != deadline.BudgetSource || got.Budget != "120" || !got.Binding {
		t.Fatalf("budget_sources=%#v preview=%+v, want the binding relative budget", profile.BudgetSources, got)
	}
}

func TestExternalDeadlineFailureSelectsExitCode(t *testing.T) {
	ext := &deadline.Deadline{At: time.Now().Add(-time.Second), Value: "v"}
	expired := ext.Check(time.Now())
	ctx, cancel := (&deadline.Deadline{At: time.Now(), Value: "v"}).Bound(context.Background())
	defer cancel()
	<-ctx.Done()
	exceeded := fmt.Errorf("step: %w", context.Cause(ctx))
	bound := markExternalDeadline(cirun.Report{ExternalDeadline: &cirun.ExternalDeadline{Binding: true}}, errors.New("run failed"))
	for _, err := range []error{expired, exceeded, bound, errors.Join(bound, errors.New("print"))} {
		if !externalDeadlineFailure(err) {
			t.Fatalf("%v: want exit %d", err, deadlineExitCode)
		}
	}
	notBinding := markExternalDeadline(cirun.Report{ExternalDeadline: &cirun.ExternalDeadline{}}, errors.New("step timed out"))
	for _, err := range []error{notBinding, context.DeadlineExceeded, errors.New("other")} {
		if externalDeadlineFailure(err) {
			t.Fatalf("%v: a failure DVA_DEADLINE did not cause took exit %d", err, deadlineExitCode)
		}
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

func TestCIExternalDeadlinePreviewUsesEndToEndLimit(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	setExternalDeadline(t, "2026-11-28T09:05:00Z")
	profile := config.CIProfile{Timeout: "10m", EndToEndTimeout: "1m"}
	got, err := ciExternalDeadlinePreview(&profile, now, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Binding {
		t.Fatalf("external deadline must not appear earlier than the one-minute end-to-end limit: %+v", got)
	}
}

func TestCIExternalDeadlinePreviewIncludesElapsedSetup(t *testing.T) {
	startedAt := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	now := startedAt.Add(50 * time.Second)
	profile := config.CIProfile{Timeout: "10m", EndToEndTimeout: "1m"}
	setExternalDeadline(t, "2026-11-28T09:01:20Z")
	got, err := ciExternalDeadlinePreview(&profile, now, startedAt)
	if err != nil || got.Binding {
		t.Fatalf("end-to-end limit should bind after elapsed setup: preview=%+v err=%v", got, err)
	}
	setExternalDeadline(t, "2026-11-28T09:00:55Z")
	got, err = ciExternalDeadlinePreview(&profile, now, startedAt)
	if err != nil || !got.Binding {
		t.Fatalf("earlier caller deadline should bind: preview=%+v err=%v", got, err)
	}
}
