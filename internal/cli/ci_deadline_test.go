package cli

import (
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

func TestCIExternalDeadlinePreviewRecordsBudgetSource(t *testing.T) {
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	shared := map[string]string{"timeout": "builtin"}
	t.Setenv(deadline.Env, "2026-11-28T18:05:00+09:00") // 09:05Z
	profile := config.CIProfile{Timeout: "10m", BudgetSources: shared}
	got, err := ciExternalDeadlinePreview(&profile, now)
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
	if got, err = ciExternalDeadlinePreview(&profile, now); err != nil || got.Binding {
		t.Fatalf("shorter profile timeout: preview = %+v, %v", got, err)
	}

	// Expired is shown, not refused: a dry run starts nothing.
	if got, err = ciExternalDeadlinePreview(&profile, now.Add(time.Hour)); err != nil || !got.Expired || got.Remaining != "0s" {
		t.Fatalf("expired: preview = %+v, %v", got, err)
	}
}

func TestCIExternalDeadlinePreviewRejectsInvalidValue(t *testing.T) {
	t.Setenv(deadline.Env, "soon")
	profile := config.CIProfile{Timeout: "10m"}
	if _, err := ciExternalDeadlinePreview(&profile, time.Now()); err == nil {
		t.Fatal("an unparseable DVA_DEADLINE must fail the dry run")
	}
	if _, ok := profile.BudgetSources["deadline"]; ok {
		t.Fatal("invalid DVA_DEADLINE was recorded as a budget source")
	}
}
