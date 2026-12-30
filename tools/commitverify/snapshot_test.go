package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSnapshotIntegrityParity(t *testing.T) {
	for _, tc := range []struct{ name, contents, want string }{
		{"clean", "package sample\n\nconst Value = 1\n", ""},
		{"whitespace", "package sample \n", "staged whitespace check"},
		{"format", "package sample\nconst Value=1\n", "unformatted staged Go files"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, run := gitFixture(t)
			ctx := t.Context()
			path := filepath.Join(dir, "new file.go")
			if err := os.WriteFile(path, []byte(tc.contents), 0600); err != nil {
				t.Fatal(err)
			}
			gitIn(t, dir, "add", "--", "new file.go")
			check := func(run runner, head, want string) {
				t.Helper()
				t.Setenv("DVA_CI_STAGED_HEAD", head)
				err := verify(ctx, "integrity", run, io.Discard)
				if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
					t.Fatalf("head %q: want %q, got %v", head, want, err)
				}
			}
			check(run, "", tc.want)
			tree, err := run(ctx, "git", "write-tree")
			if err != nil {
				t.Fatal(err)
			}
			raw, err := run(ctx, "git", "commit-tree", strings.TrimSpace(string(tree)), "-p", "HEAD", "-m", "snapshot")
			if err != nil {
				t.Fatal(err)
			}
			head := strings.TrimSpace(string(raw))
			wt := filepath.Join(t.TempDir(), "detached")
			gitIn(t, dir, "worktree", "add", "--detach", wt, head)
			queued := func(ctx context.Context, args ...string) ([]byte, error) {
				cmd := exec.CommandContext(ctx, args[0], args[1:]...)
				cmd.Dir = wt
				return cmd.Output()
			}
			if err := os.WriteFile(path, []byte("later edit\n"), 0600); err != nil {
				t.Fatal(err)
			}
			check(queued, "", "no staged changes")
			check(queued, head, tc.want)
			// Replacing the parent with the snapshot would hide every change.
			gitIn(t, wt, "replace", head+"^", head)
			check(queued, head, tc.want)
			check(queued, "wrong", "snapshot HEAD mismatch")
			gitIn(t, wt, "rm", "--", "new file.go")
			check(queued, head, "index differs")
			data, err := os.ReadFile(path)
			if err != nil || string(data) != "later edit\n" {
				t.Fatalf("source changed: %q %v", data, err)
			}
			after, err := run(ctx, "git", "write-tree")
			if err != nil || string(after) != string(tree) {
				t.Fatalf("index changed: %s %v", after, err)
			}
		})
	}
}
