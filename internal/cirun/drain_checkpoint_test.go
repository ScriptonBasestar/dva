//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestRetryCompletedLeaves(t *testing.T) {
	t.Parallel()
	at := time.Now()
	clean := false
	p := config.CIProfile{Steps: []config.CIStep{
		{Name: "prepare", Run: "true"},
		{Name: "passed", Run: "false", DependsOn: []string{"prepare"}},
		{Name: "interrupted", Run: "true", DependsOn: []string{"prepare"}},
	}}
	old := Report{ID: "original", Status: "canceled", StartedAt: at.Add(-time.Minute), FinishedAt: at,
		Request:     &RequestObservation{ID: "same", Attempt: 1, Head: "head", RetryKey: "key"},
		Provenance:  &ReceiptProvenance{ProfileSHA256: "profile", Trigger: "queue_drain"},
		Admission:   &AdmissionObservation{Outcome: "held"},
		Attestation: Attestation{Available: true, Commit: "head", Before: "inputs", After: "inputs", Dirty: &clean},
	}
	for _, s := range p.Steps {
		old.Steps = append(old.Steps, StepReport{Name: s.Name, StartedAt: at.Add(-time.Second), FinishedAt: at, Status: "succeeded"})
	}
	old.Steps[2].Status = "canceled"
	f := newIntakeFixture(t, map[string]string{"tracked": "content", ".gitignore": "ignored\n"})
	before, _, err := fingerprintInputs(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=/bin:/usr/bin"}
	plan := retryPlan{before: before}
	old.Steps[1].RetryInputs = plan.inputs(t.Context(), f.root, p.Steps[1], env, 1)
	if old.Steps[1].RetryInputs == "" {
		t.Fatal("no inputs")
	}
	now := old
	now.ID, now.Status, now.StartedAt = "retry", "running", at
	now.Request = &RequestObservation{ID: "same", Attempt: 2, Head: "head", RetryKey: "key"}
	hits := resumeSteps(&old, now, p)
	if len(hits) != 1 || hits["passed"].OriginalRunID != "original" {
		t.Fatalf("hits: %+v", hits)
	}
	plan.hits = hits
	ctx := context.WithValue(t.Context(), retryStepsKey{}, plan)
	got, err := execute(ctx, f.root, p, env, io.Discard, func([]StepReport) error { return nil })
	if err != nil || got[1].Reuse == nil || got[2].Reuse != nil || got[2].Status != "succeeded" {
		t.Fatalf("retry: %+v %v", got, err)
	}
	p.Steps[0].Run = "echo regenerated > ignored"
	if _, err := execute(ctx, f.root, p, env, io.Discard, func([]StepReport) error { return nil }); err == nil {
		t.Fatal("reused check after producer generated ignored input")
	}
	if err := os.Remove(filepath.Join(f.root, "ignored")); err != nil {
		t.Fatal(err)
	}
	for _, run := range []string{"env probe", "sh -c probe", "xargs probe", "probe", "test -f ../external", "diff -u tracked -"} {
		if plan.inputs(ctx, f.root, config.CIStep{Run: run}, env, 1) != "" {
			t.Fatalf("unproven command: %s", run)
		}
	}
	step := config.CIStep{Run: "cmp -s tracked tracked"}
	if plan.inputs(ctx, f.root, step, []string{"PATH=/usr/bin"}, 1) == "" {
		t.Fatal("system comparison not recognized")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "cmp")
	for _, body := range []string{"#!/bin/sh\nexit 0", "#!/bin/sh\nexit 1"} {
		if err := os.WriteFile(path, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
		if plan.inputs(ctx, f.root, step, []string{"PATH=" + dir}, 1) != "" {
			t.Fatal("accepted shadow comparison tool")
		}
	}
	for _, change := range []func(*Report){
		func(r *Report) { r.Fresh = true }, func(r *Report) { r.Attestation.After = "" },
		func(r *Report) { r.Request.Head = "other" }, func(r *Report) { r.Request.Base = "other" },
		func(r *Report) { r.Request.RetryKey = "changed" }, func(r *Report) { r.Request.Attempt = 3 },
		func(r *Report) { r.Status = "failed" }, func(r *Report) { r.Steps[1].UnverifiedExitCode = 3 },
		func(r *Report) { r.Steps[1].Status = "skipped" }, func(r *Report) { r.Request.ID = "elsewhere" },
	} {
		prior := old
		req := *old.Request
		prior.Request = &req
		prior.Steps = append([]StepReport(nil), old.Steps...)
		change(&prior)
		if len(resumeSteps(&prior, now, p)) != 0 {
			t.Fatalf("accepted invalid evidence: %+v", prior)
		}
	}
}
