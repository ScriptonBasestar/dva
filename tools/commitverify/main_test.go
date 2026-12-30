package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func gitFixture(t *testing.T) (string, runner) {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
	}
	git("init", "-q")
	git("config", "user.name", "test")
	git("config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "file.go"), []byte("package sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "file.go")
	git("commit", "-qm", "initial")
	run := func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		cmd.Dir = dir
		return cmd.Output()
	}
	return dir, run
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s: %v", args, out, err)
	}
}

func TestStagedGuardRealGit(t *testing.T) {
	dir, run := gitFixture(t)
	ctx := context.Background()
	if _, err := staged(ctx, run, ""); err == nil || !strings.Contains(err.Error(), "no staged") {
		t.Fatalf("empty staged selection: %v", err)
	}
	name := "with space\nand newline.go"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("package sample\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := staged(ctx, run, ""); err == nil || !strings.Contains(err.Error(), "untracked") {
		t.Fatalf("untracked: %v", err)
	}
	gitIn(t, dir, "add", "--", name)
	changes, err := staged(ctx, run, "")
	if err != nil || len(changes) != 1 || changes[0].paths[0] != name {
		t.Fatalf("staged path: %#v %v", changes, err)
	}
	if err := os.WriteFile(path, []byte("package changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := staged(ctx, run, ""); err == nil || !strings.Contains(err.Error(), "unstaged") {
		t.Fatalf("unstaged: %v", err)
	}
}

func TestStagedRejectsHiddenIndexFlags(t *testing.T) {
	for _, flag := range []string{"--assume-unchanged", "--skip-worktree"} {
		t.Run(flag, func(t *testing.T) {
			dir, run := gitFixture(t)
			gitIn(t, dir, "update-index", flag, "file.go")
			if err := os.WriteFile(filepath.Join(dir, "file.go"), []byte("package hidden\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "other.go"), []byte("package sample\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			gitIn(t, dir, "add", "other.go")
			before, err := run(context.Background(), "git", "ls-files", "-v", "-z")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := staged(context.Background(), run, ""); err == nil || !strings.Contains(err.Error(), "assume-unchanged or skip-worktree") {
				t.Fatalf("hidden flag accepted: %v", err)
			}
			after, err := run(context.Background(), "git", "ls-files", "-v", "-z")
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("index flags changed: %q -> %q: %v", before, after, err)
			}
		})
	}
}

func TestIndexFlagsMalformed(t *testing.T) {
	for _, raw := range []string{"H file", "H \x00", "Hfile\x00", "Z file\x00", "\x00"} {
		if err := checkIndexFlags([]byte(raw)); err == nil {
			t.Errorf("accepted malformed index flags %q", raw)
		}
	}
	if err := checkIndexFlags([]byte("H line\nname.go\x00")); err != nil {
		t.Fatalf("valid newline path rejected: %v", err)
	}
}

func TestGitErrorIsNotClean(t *testing.T) {
	run := func(context.Context, ...string) ([]byte, error) { return nil, errors.New("git unavailable") }
	if _, err := staged(context.Background(), run, ""); err == nil || !strings.Contains(err.Error(), "git unavailable") {
		t.Fatalf("got %v", err)
	}
}

func TestParseAndSelectConservatively(t *testing.T) {
	cases := []struct {
		data  string
		all   bool
		files []string
	}{
		{"M\x00internal/x/a.go\x00", false, []string{"./internal/x/a.go"}},
		{"M\x00docs/a.md\x00", false, nil},
		{"M\x00skills/dva/SKILL.md\x00", true, nil},
		{"D\x00docs/a.md\x00", true, nil},
		{"R100\x00a.go\x00b.go\x00", true, []string{"./b.go"}},
		{"T\x00a.go\x00", true, []string{"./a.go"}},
		{"M\x00go.mod\x00", true, nil},
	}
	for _, tc := range cases {
		changes, err := parseChanges([]byte(tc.data))
		if err != nil {
			t.Fatalf("%q: %v", tc.data, err)
		}
		sel := selectChanges(changes)
		if sel.all != tc.all || !reflect.DeepEqual(sel.goFiles, tc.files) {
			t.Errorf("%q: %#v", tc.data, sel)
		}
	}
	for _, raw := range []string{"M\x00a", "R100\x00a\x00", "U\x00a\x00", "M\x00\x00"} {
		if _, err := parseChanges([]byte(raw)); err == nil {
			t.Errorf("accepted malformed input %q", raw)
		}
	}
}

func TestVerifyStagedStaticOnly(t *testing.T) {
	for _, tc := range []struct {
		input  string
		broad  bool
		format []string
	}{
		{"M\x00internal/unit/x with space.go\x00", false, []string{"gofmt", "-s", "-l", "./internal/unit/x with space.go"}},
		{"R100\x00a.go\x00b.go\x00", true, []string{"gofmt", "-s", "-l", "./b.go"}},
		{"M\x00go.mod\x00", true, nil},
		{"M\x00docs/a.md\x00", false, nil},
	} {
		var calls [][]string
		run := func(_ context.Context, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{}, args...))
			if reflect.DeepEqual(args, []string{"git", "diff", "--cached", "--name-status", "-z", "--"}) {
				return []byte(tc.input), nil
			}
			if args[0] != "git" && args[0] != "gofmt" {
				t.Fatalf("unexpected command %v", args)
			}
			return nil, nil
		}
		var out bytes.Buffer
		if err := verify(context.Background(), "integrity", run, &out); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.String(), "requires core/full") != tc.broad {
			t.Fatalf("%q: %q", tc.input, out.String())
		}
		found := false
		for _, call := range calls {
			if reflect.DeepEqual(call, tc.format) {
				found = true
			}
		}
		if (tc.format != nil) != found {
			t.Fatalf("%q: format calls %v", tc.input, calls)
		}
	}
}

func TestVerifyRefusesOtherPhasesAndWhitespace(t *testing.T) {
	failure := errors.New("bad whitespace")
	run := func(_ context.Context, args ...string) ([]byte, error) {
		if reflect.DeepEqual(args, []string{"git", "diff", "--cached", "--name-status", "-z", "--"}) {
			return []byte("M\x00a.go\x00"), nil
		}
		if reflect.DeepEqual(args, []string{"git", "diff", "--cached", "--check"}) {
			return nil, failure
		}
		return nil, nil
	}
	if err := verify(context.Background(), "integrity", run, &bytes.Buffer{}); !errors.Is(err, failure) {
		t.Fatalf("whitespace error: %v", err)
	}
	for _, phase := range []string{"test", "compile", "lint"} {
		if err := verify(context.Background(), phase, run, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted %s", phase)
		}
	}
}
