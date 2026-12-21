// Package cimetrics observes this project's checks without deciding their result.
package cimetrics

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// observedWriter retains a completed write error without waiting for an in-flight writer.
type observedWriter struct {
	out io.Writer
	mu  sync.Mutex
	err error
}

func (w *observedWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		w.mu.Lock()
		if w.err == nil {
			w.err = err
		}
		w.mu.Unlock()
	}
	return n, err
}
func (w *observedWriter) failure() error { w.mu.Lock(); defer w.mu.Unlock(); return w.err }

func validCheck(check string) bool {
	switch check {
	case "commit-test", "dev-test", "unit", "integration", "skill-dogfood", "lint-preflight", "lint-golangci", "lint-gopls":
		return true
	default:
		return false
	}
}

func isTestCheck(check string) bool {
	switch check {
	case "commit-test", "dev-test", "unit", "integration", "skill-dogfood":
		return true
	default:
		return false
	}
}

type testNamesKey struct{}

type testNames struct {
	root    string
	ready   chan struct{}
	allowed map[string]map[string]bool
	err     error
}

// PreloadTestNames overlaps one source scan with commit package selection.
// Only a single invocation and project root may share the immutable result.
func PreloadTestNames(ctx context.Context) context.Context {
	root, ok := findProjectRoot()
	if !ok {
		return ctx
	}
	return context.WithValue(ctx, testNamesKey{}, scanTestNames(root))
}

func scanTestNames(root string) *testNames {
	names := &testNames{root: root, ready: make(chan struct{})}
	go func() {
		defer close(names.ready)
		names.allowed, names.err = LoadAllowed(root)
	}()
	return names
}

func namesForRoot(ctx context.Context, root string) *testNames {
	names, _ := ctx.Value(testNamesKey{}).(*testNames)
	if names == nil || names.root != root {
		return scanTestNames(root)
	}
	return names
}

func (names *testNames) wait(ctx context.Context) (map[string]map[string]bool, string) {
	select {
	case <-names.ready:
		if names.err != nil {
			return nil, "error"
		}
		return names.allowed, "ready"
	case <-time.After(100 * time.Millisecond):
		return nil, "timeout"
	case <-ctx.Done():
		return nil, "canceled"
	}
}

// Only use parser-sanitized labels. An open event is not a failed assertion.
func reportUnfinished(w io.Writer, id string, s Snapshot) {
	if s.FailedPackageEvents > 0 {
		_, _ = fmt.Fprintf(w, "ci-metrics: measurement=%s failed_package_events=%d\n", id, s.FailedPackageEvents)
	}
	if s.IncompleteCount == 0 {
		return
	}
	labels := make([]string, 0, len(s.Incomplete))
	for _, e := range s.Incomplete {
		labels = append(labels, fmt.Sprintf("%q/%q(%s)", e.Package, e.Test, e.Action))
	}
	slices.Sort(labels)
	_, _ = fmt.Fprintf(w, "ci-metrics: measurement=%s unfinished=%d shown=%d %s\n", id, s.IncompleteCount, min(5, len(labels)), strings.Join(labels[:min(5, len(labels))], " "))
	for _, e := range s.Completed {
		_, _ = fmt.Fprintf(w, "ci-metrics: measurement=%s slow_completed=%q/%q elapsed_seconds=%.3f timings_truncated=%t\n", id, e.Package, e.Test, elapsedRank(e), s.TimingsTruncated)
	}
}

// Run preserves the caller's stdin; the CI commit checker uses RunWithStdin
// with nil instead, matching its existing exec.Cmd contract.
func Run(ctx context.Context, checkID string, argv []string, stdout, stderr io.Writer) error {
	return RunWithStdin(ctx, checkID, argv, os.Stdin, stdout, stderr)
}

// RunWithStdin forwards non-JSON output and renders Go JSON output without
// exposing passing-test logs. Collection cannot decide the check's result.
func RunWithStdin(ctx context.Context, checkID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return runWithStdin(ctx, checkID, argv, stdin, stdout, stderr, newCollector)
}

func runWithStdin(ctx context.Context, checkID string, argv []string, stdin io.Reader, stdout, stderr io.Writer, factory func(string, string, string, time.Time) *collector) error {
	if !validCheck(checkID) {
		return errors.New("ci-metrics: unsupported check ID")
	}
	if len(argv) == 0 || argv[0] == "" {
		return errors.New("ci-metrics: missing command")
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	root, rootOK := findProjectRoot()
	retry := prepareRetryEvidence(ctx, root, checkID, argv)
	jsonEvents := hasJSONFlag(argv)
	allowed := map[string]map[string]bool(nil)
	allowOK := !jsonEvents
	var late *testNames
	if rootOK && jsonEvents {
		var status string
		names := namesForRoot(ctx, root)
		allowed, status = names.wait(ctx)
		if status == "timeout" {
			late = names
		}
		_, _ = fmt.Fprintf(stderr, "ci-metrics: test identification=%s\n", status)
		allowOK = allowed != nil
	}
	var c *collector
	var parser *Parser
	var renderer *outputRenderer
	started := time.Now()
	id, idErr := newID()
	if idErr == nil && rootOK && groupSupported() {
		c = factory(root, checkID, id, started)
		_, _ = fmt.Fprintf(stderr, "ci-metrics: measurement=%s\n", id)
	} else {
		_, _ = fmt.Fprintln(stderr, "ci-metrics: collection degraded (identity or platform unavailable)")
	}
	if jsonEvents {
		var emit func(Progress)
		if c != nil {
			emit = c.emit
		}
		parser = NewParser(allowed, emit)
		parser.pendingNames = late
	}
	outcomeWriter := &observedWriter{out: stdout}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdin, cmd.Stderr = stdin, stderr
	if checkID == "commit-test" {
		cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	}
	if parser != nil {
		renderer = newOutputRenderer(parser, outcomeWriter, explicitVerbose(argv))
		cmd.Stdout = io.MultiWriter(parser, renderer)
	} else {
		if _, ok := stdout.(*os.File); ok {
			cmd.Stdout = stdout
		} else {
			cmd.Stdout = outcomeWriter
		}
	}
	// Limit Go's pipe wait once the child exits; outer DVA cancellation remains
	// authoritative and no collector goroutine is joined without a bound. The
	// bound cuts output, not the verdict: completedPipeCut keeps a child that
	// exited successfully a success and records the output as incomplete.
	cmd.WaitDelay = 100 * time.Millisecond
	configureGroup(cmd)
	var runErr error
	var processDone bool
	var cancellation error
	if err := ctx.Err(); err != nil {
		runErr, cancellation = err, err
	} else if err := cmd.Start(); err != nil {
		runErr = err
	} else {
		pid := cmd.Process.Pid
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case runErr = <-done:
			processDone = true
		case <-ctx.Done():
			select {
			case runErr = <-done:
				processDone = true
			default:
				cancellation = ctx.Err()
				_ = stopGroup(pid)
				select {
				case runErr = <-done:
					processDone = true
				case <-time.After(200 * time.Millisecond):
					_ = killGroup(pid)
					select {
					case runErr = <-done:
						processDone = true
					case <-time.After(100 * time.Millisecond):
						runErr = ctx.Err()
					}
				}
			}
		}
		// The group is owned by this invocation; a descendant must not outlive
		// the wrapper even if it keeps a pipe open after the direct child exits.
		if groupSupported() {
			_ = killGroup(pid)
		}
	}
	runErr = preserveCancellation(runErr, cancellation)
	exitedOK := processDone && cmd.ProcessState != nil && cmd.ProcessState.Success()
	if outputErr := outcomeWriter.failure(); outputErr != nil && cancellation == nil && (runErr == nil || errors.Is(runErr, exec.ErrWaitDelay)) {
		runErr = outputErr
	}
	pipeCut, runErr := completedPipeCut(runErr, cancellation, exitedOK)
	if pipeCut {
		_, _ = fmt.Fprintln(stderr, "ci-metrics: output pipes not drained after the check exited successfully; output may be truncated")
	}
	finished := time.Now()
	outputDegraded := false
	if renderer != nil {
		renderer.Finish()
		outputDegraded = renderer.Degraded()
		if outputDegraded {
			_, _ = fmt.Fprintln(stderr, "ci-metrics: local test output incomplete; diagnostics may be truncated")
		}
	}
	var events *Snapshot
	if parser != nil {
		parser.Finish()
		if late != nil && parser.allowed != nil {
			allowOK = true
			late = nil
			_, _ = fmt.Fprintln(stderr, "ci-metrics: test identification=ready before first output")
		}
		s := parser.Snapshot()
		events = &s
		if runErr != nil {
			reportUnfinished(stderr, id, late.diagnosticSnapshot(parser, s))
		}
		if retry != nil && runErr != nil && cancellation == nil && processDone {
			if err := retry.record(ctx, id, parser, s); err != nil {
				_, _ = fmt.Fprintf(stderr, "ci-metrics: retry evidence unavailable: %v\n", err)
			}
		}
	}
	if c != nil {
		wall := finished.Sub(started).Milliseconds()
		outcome := "succeeded"
		if runErr != nil {
			outcome = "failed"
		}
		if errors.Is(cancellation, context.DeadlineExceeded) {
			outcome = "timed_out"
		} else if cancellation != nil {
			outcome = "canceled"
		}
		r := Record{Schema: recordSchema, ID: id, Check: checkID, StartedAt: started.UTC(), FinishedAt: finished.UTC(), WallMS: &wall, Status: "complete", Outcome: outcome, Events: events, Options: safeOptions(argv, allowed)}
		if isTestCheck(checkID) && !jsonEvents {
			r.Status, r.Reason = "partial", "structured test events unavailable"
		}
		if outputDegraded {
			r.Status, r.Reason, r.OutputDegraded = "partial", "local test output incomplete", true
		}
		if pipeCut {
			r.Status, r.Reason, r.OutputDegraded = "partial", "output pipes not drained after a successful exit", true
		}
		if !allowOK {
			r.Status, r.Reason = "partial", "test allowlist unavailable"
		}
		if !processDone && runErr != nil {
			r.Status, r.Reason = "partial", "process completion not observed"
		}
		if processDone && cmd.ProcessState != nil {
			code := cmd.ProcessState.ExitCode()
			r.ExitCode = &code
			r.Signal = signalName(cmd.ProcessState)
		}
		if warning := c.finish(r); warning != "" {
			_, _ = fmt.Fprintf(stderr, "ci-metrics: %s (measurement=%s)\n", warning, id)
		}
	}
	return runErr
}

func preserveCancellation(runErr, cancellation error) error {
	if cancellation != nil && (runErr == nil || errors.Is(runErr, exec.ErrWaitDelay)) {
		return errors.Join(runErr, cancellation)
	}
	return runErr
}

// completedPipeCut undoes exec.ErrWaitDelay for a check that finished on its
// own. The command is built without a context (exec.Command above), so Wait
// reports that error only when the child exited successfully and its output
// pipes stayed open past WaitDelay, for example while the copy is still
// draining on a loaded runner or a descendant holds the pipe. The child's exit
// is the verdict, so the run stays a success; cut reports that output was lost
// and the record must say so. A cancellation, a failed or unobserved exit, and
// any other error are returned unchanged.
func completedPipeCut(runErr, cancellation error, exitedOK bool) (cut bool, err error) {
	if cancellation == nil && exitedOK && errors.Is(runErr, exec.ErrWaitDelay) {
		return true, nil
	}
	return false, runErr
}

func hasJSONFlag(argv []string) bool {
	enabled := false
	for _, v := range argv {
		if v == "-args" || v == "--" {
			break
		}
		if v == "-json" {
			enabled = true
			continue
		}
		if raw, ok := strings.CutPrefix(v, "-json="); ok {
			if value, err := strconv.ParseBool(raw); err == nil {
				enabled = value
			}
		}
	}
	return enabled
}

func findProjectRoot() (string, bool) {
	dir, err := os.Getwd()
	if err != nil {
		return "", false
	}
	for {
		if info, e := os.Stat(filepath.Join(dir, ".git")); e == nil && (info.IsDir() || info.Mode().IsRegular()) {
			b, e := readSmall(filepath.Join(dir, "go.mod"), 2*1024*1024)
			if e == nil && strings.HasPrefix(string(b), "module "+module+"\n") {
				return dir, true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}
