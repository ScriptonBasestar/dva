//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueueCEContextBinding(t *testing.T) {
	rec := QueueRequestRecord{Top: "/repo/worktree", CommonDir: "/repo/.git"}
	valid := queueCEContext{SchemaVersion: 1, Root: rec.Top, CommonDir: rec.CommonDir, Branch: "dev/example", Task: "work-1"}
	branch := "refs/heads/dev/example"
	if !valid.matches(rec, branch) {
		t.Fatal("valid matching context rejected")
	}
	for _, bad := range []queueCEContext{
		{SchemaVersion: 2, Root: rec.Top, CommonDir: rec.CommonDir, Branch: valid.Branch, Task: valid.Task},
		{SchemaVersion: 1, Root: "/else", CommonDir: rec.CommonDir, Branch: valid.Branch, Task: valid.Task},
		{SchemaVersion: 1, Root: rec.Top, CommonDir: "/else/.git", Branch: valid.Branch, Task: valid.Task},
		{SchemaVersion: 1, Root: rec.Top, CommonDir: rec.CommonDir, Branch: "develop", Task: valid.Task},
		{SchemaVersion: 1, Root: rec.Top, CommonDir: rec.CommonDir, Branch: valid.Branch, Task: "../unsafe"},
	} {
		if bad.matches(rec, branch) {
			t.Fatalf("accepted mismatched context: %+v", bad)
		}
	}
}

func TestQueueContextExplicitAndPrimaryCheckout(t *testing.T) {
	top := t.TempDir()
	if err := os.Mkdir(filepath.Join(top, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	rec := QueueRequestRecord{Top: top, CommonDir: filepath.Join(top, ".git")}
	for _, original := range []QueueSubmission{
		{TaskID: "given-task", RepositoryID: "given-repo", Branch: "refs/heads/develop"},
		{Branch: "refs/heads/develop"},
		{},
	} {
		got := original
		resolveQueueContext(context.Background(), rec, &got)
		if got != original {
			t.Fatalf("primary or explicit identity changed: %+v", got)
		}
	}
}

func TestCommittedRepositoryID(t *testing.T) {
	const declaration = "schema-version: 2\nrepository-id: sample-repo\n"
	f := newIntakeFixture(t, map[string]string{"dva.yml": intakeConfig, ".ce/task-runtime.yaml": declaration})
	head := headOf(t, f.root)
	rec := QueueRequestRecord{Top: f.root, Head: head}
	for _, sub := range []QueueSubmission{{}, {Branch: "refs/heads/develop"}, {Kind: "ci"}} {
		resolveQueueContext(context.Background(), rec, &sub)
		if sub.RepositoryID != "sample-repo" || sub.TaskID != "" {
			t.Fatalf("unexpected attribution: %+v", sub)
		}
	}
	explicit := QueueSubmission{RepositoryID: "override"}
	resolveQueueContext(context.Background(), rec, &explicit)
	if explicit.RepositoryID != "override" {
		t.Fatal("explicit repository ID overwritten")
	}
	if got := committedRepositoryID(context.Background(), rec); got != "sample-repo" {
		t.Fatalf("repo id = %q", got)
	}
	if err := os.WriteFile(filepath.Join(f.root, ".ce", "task-runtime.yaml"), []byte("repository-id: different\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := committedRepositoryID(context.Background(), rec); got != "sample-repo" {
		t.Fatalf("uncommitted declaration affected attribution: %q", got)
	}
	rec.Head = strings.Repeat("a", 40)
	if got := committedRepositoryID(context.Background(), rec); got != "" {
		t.Fatalf("unknown commit accepted: %q", got)
	}
}
