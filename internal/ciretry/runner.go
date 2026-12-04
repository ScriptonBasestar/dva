// Package ciretry replays one recorded Go test under a host-wide bounded budget.
package ciretry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/procgroup"
	"github.com/ScriptonBasestar/dva/internal/statedir"
)

const budget = 5 * time.Minute

type failure struct {
	Package string `json:"package"`
	Test    string `json:"test"`
}

type evidence struct {
	Schema    string    `json:"schema"`
	ID        string    `json:"id"`
	Root      string    `json:"root"`
	Commit    string    `json:"commit"`
	Check     string    `json:"check"`
	Args      []string  `json:"args"`
	Failures  []failure `json:"failures"`
	Completed bool      `json:"completed"`
}

type attempt struct {
	Candidate string        `json:"candidate"`
	Status    string        `json:"status"`
	Elapsed   time.Duration `json:"elapsed_ns"`
}
type journal struct {
	Attempts []attempt `json:"attempts"`
}

// Result identifies the verdict and whether it came from an earlier attempt.
type Result struct {
	Status  string        `json:"status"`
	Reused  bool          `json:"reused"`
	Elapsed time.Duration `json:"elapsed_ns"`
}

var idPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
var packagePattern = regexp.MustCompile(`^github\.com/ScriptonBasestar/dva/[A-Za-z0-9_./-]+$`)
var testPattern = regexp.MustCompile(`^Test[A-Za-z0-9_]+(?:/[A-Za-z0-9_.=,:+-]+)*$`)

// Run executes one previously recorded failure or returns its stored verdict.
func Run(ctx context.Context, id, root string, stdout, stderr io.Writer) (result Result, retErr error) {
	started := time.Now()
	ctx, deadlineCancel := context.WithTimeout(ctx, budget)
	defer deadlineCancel()
	if !idPattern.MatchString(id) {
		return Result{}, errors.New("invalid measurement ID")
	}
	if !procgroup.Supported {
		return Result{}, errors.New("retry requires process group support")
	}
	host, err := statedir.HostRoot()
	if err != nil {
		return Result{}, err
	}
	lock, err := acquireLock(filepath.Join(host, "ci-retry"))
	if err != nil {
		return Result{}, err
	}
	defer func() { retErr = errors.Join(retErr, lock.Close()) }()

	var ev evidence
	if err := readPrivateJSON(filepath.Join(host, "ci-retry-evidence", id+".json"), &ev); err != nil {
		return Result{}, fmt.Errorf("read retry evidence: %w", err)
	}
	if err := validateEvidence(ev, id); err != nil {
		return Result{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return Result{}, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return Result{}, err
	}
	candidate, err := verifyCandidate(ctx, root, ev)
	if err != nil {
		return Result{}, err
	}

	path := filepath.Join(host, "ci-retry", id+".json")
	var j journal
	if err := readPrivateJSON(path, &j); err != nil && !errors.Is(err, os.ErrNotExist) {
		return Result{}, fmt.Errorf("read retry state: %w", err)
	}
	used := time.Duration(0)
	for _, a := range j.Attempts {
		if a.Status == "running" {
			return Result{}, errors.New("previous retry did not finish; execution refused")
		}
		if a.Elapsed < 0 || a.Elapsed > budget {
			return Result{}, errors.New("invalid retry timing state")
		}
		used += a.Elapsed
		if a.Candidate == candidate {
			r := Result{Status: a.Status, Reused: true, Elapsed: a.Elapsed}
			if a.Status != "passed" {
				return r, fmt.Errorf("previous retry %s", a.Status)
			}
			return r, nil
		}
	}
	if used >= budget {
		return Result{}, errors.New("retry cumulative budget exhausted")
	}
	j.Attempts = append(j.Attempts, attempt{Candidate: candidate, Status: "running"})
	if err := writePrivateJSON(path, j); err != nil {
		return Result{}, err
	}

	remaining := budget - used - time.Since(started)
	if remaining <= 0 {
		return Result{}, errors.New("retry cumulative budget exhausted")
	}
	runCtx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	status, runErr := runTest(runCtx, root, ev, stdout, stderr)
	last := len(j.Attempts) - 1
	j.Attempts[last].Status = status
	if verifyErr := verifyUnchanged(ctx, root, candidate); verifyErr != nil {
		j.Attempts[last].Status = "invalid"
		runErr = errors.Join(runErr, verifyErr)
	}
	elapsed := time.Since(started)
	if elapsed > budget-used {
		j.Attempts[last].Status = "timed_out"
		runErr = errors.Join(runErr, errors.New("retry exceeded cumulative wall budget"))
		elapsed = budget - used
	}
	j.Attempts[last].Elapsed = elapsed
	if err := writePrivateJSON(path, j); err != nil {
		return Result{}, errors.Join(runErr, err)
	}
	r := Result{Status: j.Attempts[last].Status, Elapsed: elapsed}
	return r, runErr
}

func validateEvidence(ev evidence, id string) error {
	if ev.Schema != "dva-ci-retry-evidence/1" || ev.ID != id || !ev.Completed || !filepath.IsAbs(ev.Root) || !shaPattern.MatchString(ev.Commit) || len(ev.Failures) != 1 {
		return errors.New("invalid or unsupported retry evidence")
	}
	if ev.Check != "dev-test" && ev.Check != "unit" && ev.Check != "integration" {
		return errors.New("unsupported check")
	}
	allowed := map[string]bool{"-race": true, "-cover": true, "-tags=integration": true}
	seen := make(map[string]bool)
	for _, arg := range ev.Args {
		if !allowed[arg] || seen[arg] {
			return errors.New("unsupported or duplicate original test option")
		}
		seen[arg] = true
	}
	if (ev.Check == "integration") != seen["-tags=integration"] {
		return errors.New("inconsistent test options")
	}
	f := ev.Failures[0]
	if !localRetrySelector(ev.Check, f.Package, f.Test) {
		return errors.New("recorded test is not classified as a local bounded retry")
	}
	if !packagePattern.MatchString(f.Package) || strings.Contains(f.Package, "..") || !testPattern.MatchString(f.Test) {
		return errors.New("invalid recorded Go test selector")
	}
	return nil
}

func git(ctx context.Context, root string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	cmd.Env = cleanEnv()
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func verifyCandidate(ctx context.Context, root string, ev evidence) (string, error) {
	oldCommon, err := git(ctx, ev.Root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	newCommon, err := git(ctx, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || oldCommon != newCommon {
		return "", errors.New("retry candidate is not in the recorded repository")
	}
	candidate, err := git(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil || !shaPattern.MatchString(candidate) {
		return "", errors.New("invalid candidate HEAD")
	}
	if _, err := git(ctx, root, "merge-base", "--is-ancestor", ev.Commit, candidate); err != nil {
		return "", errors.New("candidate must descend from failed commit")
	}
	return candidate, verifyUnchanged(ctx, root, candidate)
}

func verifyUnchanged(ctx context.Context, root, candidate string) error {
	head, err := git(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil || head != candidate {
		return errors.New("candidate changed during retry")
	}
	state, err := git(ctx, root, "status", "--porcelain", "--untracked-files=all")
	if err != nil || state != "" {
		return errors.New("retry requires an unchanged clean candidate")
	}
	return nil
}

func cleanEnv() []string {
	var out []string
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if key == "GOFLAGS" || key == "GOWORK" || key == "GOENV" || key == "GOTOOLCHAIN" || strings.HasPrefix(key, "GIT_") {
			continue
		}
		out = append(out, v)
	}
	return append(out, "GOENV=off", "GOWORK=off", "GOFLAGS=-p=1")
}

func runTest(ctx context.Context, root string, ev evidence, stdout, stderr io.Writer) (string, error) {
	f := ev.Failures[0]
	parts := strings.Split(f.Test, "/")
	for i, p := range parts {
		parts[i] = "^" + regexp.QuoteMeta(p) + "$"
	}
	args := append([]string{"test", "-json"}, ev.Args...)
	args = append(args, "-count=1", "-parallel=1", "-timeout=4m55s", "-run", strings.Join(parts, "/"), f.Package)
	cmd := exec.Command("go", args...)
	observer := &testObserver{test: f.Test, pkg: f.Package, output: stdout}
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = root, cleanEnv(), observer, stderr
	if err := procgroup.Start(cmd); err != nil {
		return "failed", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		procgroup.Cleanup(cmd.Process.Pid)
		if err != nil {
			return "failed", err
		}
		if !observer.passed || observer.invalid || observer.pending.Len() != 0 {
			return "failed", errors.New("recorded test did not produce a valid pass event")
		}
		return "passed", nil
	case <-ctx.Done():
		procgroup.Terminate(cmd.Process.Pid, done)
		return "timed_out", ctx.Err()
	}
}

// testObserver requires an exact terminal event from the recorded package and
// test. A successful Go command with zero matching tests is not a pass.
type testObserver struct {
	pkg, test       string
	passed, invalid bool
	pending         bytes.Buffer
	output          io.Writer
}

func (o *testObserver) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		line, rest, found := bytes.Cut(p, []byte{'\n'})
		if o.pending.Len()+len(line) > 1024*1024 {
			return 0, errors.New("go test event exceeds 1 MiB")
		}
		o.pending.Write(line)
		if !found {
			break
		}
		var event struct{ Action, Package, Test, Output string }
		if err := json.Unmarshal(o.pending.Bytes(), &event); err != nil {
			o.invalid = true
		} else {
			if event.Output != "" && o.output != nil {
				_, _ = io.WriteString(o.output, event.Output)
			}
			if event.Package == o.pkg && event.Test == o.test && event.Action == "pass" {
				o.passed = true
			}
		}
		o.pending.Reset()
		p = rest
	}
	return n, nil
}
