//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const sourceTestBranch = "dev/actor/host/feat/sample-task"

// fakeCE installs a ce whose `task run-status` prints answer. Every other
// command fails, as `task context show` does in many real worktrees.
func fakeCE(t *testing.T, answer string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".local", "share", "ce", "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ \"$1 $2 $3 $4\" = 'task run-status sample-task --json' ] || exit 1\ncat <<'JSON'\n" + answer + "\nJSON\n"
	if err := os.WriteFile(filepath.Join(dir, "ce"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

func ceRun(task, source, branch, worktree string) string {
	return fmt.Sprintf(`{"schemaVersion":1,"task":%q,"execution":{"source":%q,"branch":%q,"worktree":%q}}`, task, source, branch, worktree)
}

func TestSourceBranch(t *testing.T) {
	f := newTargetFixture(t)
	top := f.worktree(t, sourceTestBranch, "develop")
	rec := QueueRequestRecord{Top: top, Head: headOf(t, top)}
	target := rec
	target.SupersedeBranch = developTracking
	valid := ceRun("sample-task", "release/2", sourceTestBranch, top)
	at := QueueSubmission{Branch: "refs/heads/" + sourceTestBranch}
	for _, tc := range []struct {
		name, answer, declared string
		rec                    QueueRequestRecord
		in                     QueueSubmission
		source, from, task     string
	}{
		{name: "git config first", answer: valid, declared: "main", rec: target, in: at, source: "main", from: "git_config"},
		{name: "unsafe git config", answer: valid, declared: "-x", rec: rec, in: at, source: "release/2", from: "ce_task", task: "sample-task"},
		{name: "ce", answer: valid, rec: target, in: at, source: "release/2", from: "ce_task", task: "sample-task"},
		{name: "ce keeps task", answer: valid, rec: rec, in: QueueSubmission{Branch: at.Branch, TaskID: "given"}, source: "release/2", from: "ce_task", task: "given"},
		{name: "ce other branch", answer: ceRun("sample-task", "develop", "dev/a/b/feat/sample-task", top), rec: rec, in: at},
		{name: "ce other worktree", answer: ceRun("sample-task", "develop", sourceTestBranch, "/else"), rec: rec, in: at},
		{name: "ce other task", answer: ceRun("other", "develop", sourceTestBranch, top), rec: rec, in: at},
		{name: "ce unsafe source", answer: ceRun("sample-task", "refs/heads/develop", sourceTestBranch, top), rec: rec, in: at},
		{name: "ce not json", answer: "failed", rec: target, in: at, source: "develop", from: "queue_target"},
		{name: "ci", answer: valid, rec: rec, in: QueueSubmission{Branch: at.Branch, Kind: "ci"}},
		{name: "unknown branch", answer: valid, declared: "main", rec: target, source: "develop", from: "queue_target"},
		{name: "unknown", answer: valid, rec: rec},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakeCE(t, tc.answer)
			key := "branch." + sourceTestBranch + ".ce-source"
			if tc.declared != "" {
				f.git(t, f.root, "config", "--local", key, tc.declared)
				defer f.git(t, f.root, "config", "--local", "--unset", key)
			}
			got := tc.in
			resolveSourceBranch(t.Context(), tc.rec, &got)
			if got.SourceBranch != tc.source || got.SourceBranchFrom != tc.from || got.TaskID != tc.task {
				t.Fatalf("source = %q from %q task %q", got.SourceBranch, got.SourceBranchFrom, got.TaskID)
			}
		})
	}
}

func TestIntakeRecordsSourceBranch(t *testing.T) {
	f := newTargetFixture(t)
	fakeCE(t, "failed")
	f.git(t, f.root, "config", "--local", "branch.develop.ce-source", "main")
	head := headOf(t, f.dev)
	f.integrate(t, head)
	rec := f.recorded(t, IntakeRequest{Dir: f.dev, CheckDirty: true})
	if got := rec.Submissions[0]; got.SourceBranch != "main" || got.SourceBranchFrom != sourceFromGitConfig {
		t.Fatalf("submission = %+v", got)
	}
	next := f.commit(t, f.dev, "next")
	f.integrate(t, next)
	rec = f.recorded(t, IntakeRequest{Head: next})
	if got := rec.Submissions[0]; got.SourceBranch != "develop" || got.SourceBranchFrom != sourceFromTarget {
		t.Fatalf("pinned submission = %+v", got)
	}
}

// A background child of the killed command must not hold the caller.
func TestBoundedOutputEndsWithoutThePipe(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "sleep 5 & wait")
	cmd.WaitDelay = 100 * time.Millisecond
	start := time.Now()
	if _, err := boundedOutput(cmd, 1<<10); err == nil {
		t.Fatal("a timed out command succeeded")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("held for %s", took)
	}
	if _, err := boundedOutput(exec.CommandContext(t.Context(), "/bin/sh", "-c", "echo 12345"), 3); err == nil {
		t.Fatal("output over the limit accepted")
	}
}
