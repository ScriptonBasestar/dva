// Command commitverify checks staged changes without changing the index or source.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

type runner func(context.Context, ...string) ([]byte, error)
type change struct {
	status string
	paths  []string
}
type selection struct {
	goFiles []string
	all     bool
}

func main() {
	phase := flag.String("phase", "integrity", "integrity")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "commitverify: unexpected argument")
		os.Exit(2)
	}
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	if err := verify(ctx, *phase, execCommand, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "commitverify: %v\n", err)
		os.Exit(1)
	}
}

func execCommand(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

func verify(ctx context.Context, phase string, run runner, out io.Writer) error {
	if phase != "integrity" {
		return fmt.Errorf("unknown phase %q", phase)
	}
	// The drain checks the canonical snapshot against the recorded tree and
	// parent. Require the same checkout and an untouched index at step time.
	head := os.Getenv("DVA_CI_STAGED_HEAD")
	base := ""
	if head != "" {
		// Use the same original objects as the drain, including when resolving
		// the parent or its tree in a repository with replacement refs.
		execute := run
		run = func(ctx context.Context, args ...string) ([]byte, error) {
			if args[0] == "git" {
				args = append([]string{"git", "--no-replace-objects"}, args[1:]...)
			}
			return execute(ctx, args...)
		}
		current, err := run(ctx, "git", "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil || head != strings.TrimSpace(string(current)) {
			return errors.New("staged snapshot HEAD mismatch")
		}
		if _, err := run(ctx, "git", "diff", "--cached", "--quiet", head, "--"); err != nil {
			return fmt.Errorf("index differs from staged snapshot: %w", err)
		}
		base = head + "^"
	}
	changes, err := staged(ctx, run, base)
	if err != nil {
		return err
	}
	sel := selectChanges(changes)
	check := []string{"git", "diff", "--cached", "--check"}
	if base != "" {
		check = append(check, base, "--")
	}
	if details, err := run(ctx, check...); err != nil {
		return fmt.Errorf("staged whitespace check: %w\n%s", err, details)
	}
	if len(sel.goFiles) > 0 {
		args := append([]string{"gofmt", "-s", "-l"}, sel.goFiles...)
		bad, err := run(ctx, args...)
		if err != nil {
			return fmt.Errorf("gofmt: %w", err)
		}
		if len(bad) != 0 {
			return fmt.Errorf("unformatted staged Go files: %s", bad)
		}
	}
	if sel.all {
		if _, err := fmt.Fprintln(out, "broad change requires core/full verification; run dva ci core or dva ci full"); err != nil {
			return err
		}
	}
	return nil
}

func staged(ctx context.Context, run runner, base string) ([]change, error) {
	flags, err := run(ctx, "git", "ls-files", "-v", "-z")
	if err != nil {
		return nil, fmt.Errorf("inspect index flags: %w", err)
	}
	if err := checkIndexFlags(flags); err != nil {
		return nil, err
	}
	if _, err := run(ctx, "git", "diff", "--quiet", "--"); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return nil, errors.New("unstaged tracked changes: worktree must equal index")
		}
		return nil, fmt.Errorf("inspect unstaged changes: %w", err)
	}
	unmerged, err := run(ctx, "git", "ls-files", "--unmerged", "-z")
	if err != nil {
		return nil, fmt.Errorf("inspect unmerged entries: %w", err)
	}
	if len(unmerged) != 0 {
		return nil, errors.New("unmerged entries: resolve before verification")
	}
	untracked, err := run(ctx, "git", "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, fmt.Errorf("inspect untracked files: %w", err)
	}
	if len(untracked) != 0 {
		return nil, errors.New("nonignored untracked files: worktree must equal index")
	}
	args := []string{"git", "diff", "--cached", "--name-status", "-z"}
	if base != "" {
		args = append(args, base)
	}
	raw, err := run(ctx, append(args, "--")...)
	if err != nil {
		return nil, fmt.Errorf("inspect staged changes: %w", err)
	}
	return parseChanges(raw)
}

func checkIndexFlags(raw []byte) error {
	if len(raw) == 0 {
		return nil
	}
	if raw[len(raw)-1] != 0 {
		return errors.New("unterminated index flag listing")
	}
	for record := range bytes.SplitSeq(raw[:len(raw)-1], []byte{0}) {
		if len(record) < 3 || record[1] != ' ' {
			return errors.New("malformed index flag listing")
		}
		tag := record[0]
		if tag == 'S' || (tag >= 'a' && tag <= 'z') {
			return fmt.Errorf("index has assume-unchanged or skip-worktree flag: %q", record[2:])
		}
		if !bytes.ContainsRune([]byte("HMRCK?"), rune(tag)) {
			return fmt.Errorf("unknown index flag tag %q", tag)
		}
	}
	return nil
}

func parseChanges(raw []byte) ([]change, error) {
	if len(raw) == 0 {
		return nil, errors.New("no staged changes")
	}
	if raw[len(raw)-1] != 0 {
		return nil, errors.New("unterminated staged name-status")
	}
	parts := bytes.Split(raw[:len(raw)-1], []byte{0})
	var result []change
	for len(parts) > 0 {
		status := string(parts[0])
		parts = parts[1:]
		if !validStatus(status) {
			return nil, fmt.Errorf("unsupported staged status %q", status)
		}
		n := 1
		if status[0] == 'R' || status[0] == 'C' {
			n = 2
		}
		if len(parts) < n {
			return nil, errors.New("incomplete staged name-status")
		}
		c := change{status: status}
		for _, part := range parts[:n] {
			if len(part) == 0 {
				return nil, errors.New("empty staged path")
			}
			c.paths = append(c.paths, string(part))
		}
		result = append(result, c)
		parts = parts[n:]
	}
	return result, nil
}

func validStatus(status string) bool {
	if len(status) == 1 {
		return strings.ContainsRune("AMDT", rune(status[0]))
	}
	if len(status) < 2 || (status[0] != 'R' && status[0] != 'C') {
		return false
	}
	for _, c := range status[1:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func selectChanges(changes []change) selection {
	var s selection
	for _, c := range changes {
		if strings.ContainsAny(c.status[:1], "DRCT") {
			s.all = true
		}
		for i, path := range c.paths {
			shared := path == "go.mod" || path == "go.sum" || path == "dva.yml" || path == "Makefile" || strings.HasPrefix(path, ".github/") || strings.HasPrefix(path, "scripts/") || strings.HasPrefix(path, "tools/") || strings.HasPrefix(path, "skills/") || path == "internal/config/schema.json" || path == "internal/cli/dva_guide_template.txt"
			if shared || (!strings.HasSuffix(path, ".md") && !strings.HasSuffix(path, ".go")) {
				s.all = true
			}
			if strings.HasSuffix(path, ".go") && c.status[0] != 'D' && ((c.status[0] != 'R' && c.status[0] != 'C') || i == len(c.paths)-1) {
				s.goFiles = append(s.goFiles, "./"+path)
			}
		}
	}
	return s
}
