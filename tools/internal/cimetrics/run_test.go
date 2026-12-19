//go:build darwin || linux || freebsd || netbsd || openbsd

package cimetrics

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
	"strings"
	"testing"
	"time"
)

func TestPreserveCancellation(t *testing.T) {
	childFailure := errors.New("child failed")
	for _, tc := range []struct {
		name                                       string
		runErr, cancellation                       error
		wantCancellation, wantWaitDelay, wantChild bool
	}{
		{"cancel after success", nil, context.Canceled, true, false, false},
		{"cancel with pipe wait", exec.ErrWaitDelay, context.Canceled, true, true, false},
		{"deadline with pipe wait", exec.ErrWaitDelay, context.DeadlineExceeded, true, true, false},
		{"child failure unchanged", childFailure, context.Canceled, false, false, true},
		{"completed pipe failure unchanged", exec.ErrWaitDelay, nil, false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := preserveCancellation(tc.runErr, tc.cancellation)
			if errors.Is(got, tc.cancellation) != tc.wantCancellation || errors.Is(got, exec.ErrWaitDelay) != tc.wantWaitDelay || errors.Is(got, childFailure) != tc.wantChild {
				t.Fatalf("preserveCancellation(%v, %v) = %v", tc.runErr, tc.cancellation, got)
			}
		})
	}
}

func TestCompletedPipeCut(t *testing.T) {
	childFailure := errors.New("child failed")
	canceledWait := errors.Join(exec.ErrWaitDelay, context.Canceled)
	for _, tc := range []struct {
		name         string
		runErr       error
		cancellation error
		exitedOK     bool
		wantErr      error
		wantCut      bool
	}{
		{"successful exit with pipe wait", exec.ErrWaitDelay, nil, true, nil, true},
		{"canceled pipe wait unchanged", canceledWait, context.Canceled, true, canceledWait, false},
		{"unobserved exit unchanged", exec.ErrWaitDelay, nil, false, exec.ErrWaitDelay, false},
		{"child failure unchanged", childFailure, nil, false, childFailure, false},
		{"other error after success unchanged", childFailure, nil, true, childFailure, false},
		{"clean success", nil, nil, true, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cut, got := completedPipeCut(tc.runErr, tc.cancellation, tc.exitedOK)
			if got != tc.wantErr || cut != tc.wantCut {
				t.Fatalf("completedPipeCut(%v, %v, %v) = %v, %v", tc.runErr, tc.cancellation, tc.exitedOK, got, cut)
			}
		})
	}
}

func awaitRecord(t *testing.T, state string) (Record, []byte) {
	t.Helper()
	root, ok := findProjectRoot()
	if !ok {
		t.Fatal("project root not found")
	}
	key, ok := repositoryKey(root)
	if !ok {
		t.Fatal("repository identity unavailable")
	}
	var names []string
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		names, _ = filepath.Glob(filepath.Join(state, key, "*.json"))
		if len(names) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(names) != 1 {
		var observed []string
		_ = filepath.WalkDir(state, func(path string, entry os.DirEntry, err error) error {
			if err == nil {
				observed = append(observed, path)
			}
			return err
		})
		t.Fatalf("expected one record, got %v; state entries: %v", names, observed)
	}
	b, err := os.ReadFile(names[0])
	if err != nil {
		t.Fatal(err)
	}
	var rec Record
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	return rec, b
}

func waitFixtureCollector(ctx context.Context, c *collector) error {
	for _, done := range []<-chan struct{}{c.done, c.metadataDone} {
		select {
		case <-done:
			continue
		default:
		}
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func trackFixtureCollector(t *testing.T, c *collector) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := waitFixtureCollector(ctx, c); err != nil {
			t.Errorf("fixture collector or metadata did not finish before cleanup: %v", err)
		}
	})
}

// observedRun waits for this fixture's writer and metadata after its assertions
// and before t.TempDir cleanup, without changing production's bounded finish.
func observedRun(t *testing.T, ctx context.Context, args []string, stdout, stderr io.Writer) error {
	t.Helper()
	return observedRunWithStdin(t, ctx, args, nil, stdout, stderr)
}

func observedRunWithStdin(t *testing.T, ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	t.Helper()
	factory := func(root, check, id string, start time.Time) *collector {
		c := newCollector(root, check, id, start)
		trackFixtureCollector(t, c)
		return c
	}
	return runWithStdin(ctx, "unit", args, stdin, stdout, stderr, factory)
}

func TestMetricsRunPreservesCheckFailureWhenStorageFails(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_PROJECT_CI_METRICS_DIR", link)
	var out, stderr bytes.Buffer
	err := observedRun(t, context.Background(), []string{"/bin/sh", "-c", `printf 'live output'; printf 'child error' >&2; exit 42`}, &out, &stderr)
	var child *exec.ExitError
	if !errors.As(err, &child) || child.ExitCode() != 42 {
		t.Fatalf("child exit lost: %v", err)
	}
	if out.String() != "live output" || !strings.Contains(stderr.String(), "child error") {
		t.Fatalf("output lost: %q / %q", out.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "collection partial") {
		t.Fatalf("storage failure hidden: %q", stderr.String())
	}
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatalf("wrote through state symlink: %v %v", entries, err)
	}
}

func TestMetricsMalformedProgressDoesNotSuppressOutputOrLeakSecrets(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_PROJECT_CI_METRICS_DIR", state)
	secret := "sensitive-example-for-fixture"
	line := fmt.Sprintf(`{"Action":"run","Package":%q,"Test":%q}`, module+"/tools/internal/cimetrics", "TestMetricsMalformedProgressDoesNotSuppressOutputOrLeakSecrets/"+secret)
	output := fmt.Sprintf(`{"Action":"output","Package":%q,"Output":%q}`, module+"/tools/internal/cimetrics", secret)
	args := []string{"/bin/sh", "-c", `printf '%s\n' "$1" "$2" "$3"`, "sh", "not-json", line, output, "-json"}
	var out, stderr bytes.Buffer
	if err := observedRun(t, context.Background(), args, &out, &stderr); err != nil {
		t.Fatalf("successful check turned failure: %v", err)
	}
	if got := out.String(); got != "" || strings.Contains(got, secret) || strings.Contains(got, "not-json") {
		t.Fatalf("raw, malformed or unfinished JSON output escaped: %q", got)
	}
	if !strings.Contains(stderr.String(), "collection partial") {
		t.Fatalf("malformed input not reported: %q", stderr.String())
	}
	rec, b := awaitRecord(t, state)
	if rec.Outcome != "succeeded" || rec.Status != "partial" || !rec.OutputDegraded {
		t.Fatalf("result/coverage conflated: %+v", rec)
	}
	if strings.Contains(string(b), secret) || strings.Contains(string(b), state) {
		t.Fatalf("sensitive input appeared in summary: %s", b)
	}
	paths, err := filepath.Glob(filepath.Join(state, "*", "*.events.jsonl"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("events: %v %v", paths, err)
	}
	progress, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(progress), secret) || strings.Contains(string(progress), state) {
		t.Fatalf("sensitive input appeared in progress: %s", progress)
	}
}

func TestMetricsRunDoesNotSuppressOriginalOutputFailure(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_PROJECT_CI_METRICS_DIR", state)
	// A child that exits immediately can hit WaitDelay before the first
	// stdout copy on a busy host. Echo one byte back to the child from the
	// same Write that exercises failOutput, so it cannot exit before copying.
	in, ack, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer ack.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	args := []string{"/bin/sh", "-c", `printf '\n'; IFS= read -r line`}
	err = observedRunWithStdin(t, ctx, args, in, io.MultiWriter(ack, failOutput{}), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "fixture output failure") {
		t.Fatalf("original stdout error hidden: %v", err)
	}
}

func TestMetricsRunWithoutJSONMarksTestCoveragePartial(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_PROJECT_CI_METRICS_DIR", state)
	// Regular files give the child direct descriptors, so this classification
	// test does not depend on the deadline for copying subprocess pipes.
	out, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	if err := observedRun(t, context.Background(), []string{"/bin/sh", "-c", "printf plain-output"}, out, stderr); err != nil {
		t.Fatal(err)
	}
	output, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != "plain-output" {
		t.Fatalf("non-JSON output changed: %q", output)
	}
	rec, _ := awaitRecord(t, state)
	if rec.Outcome != "succeeded" || rec.Status != "partial" || rec.Reason != "structured test events unavailable" || rec.OutputDegraded {
		t.Fatalf("missing structured events misclassified: %+v", rec)
	}
	diagnostics, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(diagnostics), "collection partial") {
		t.Fatalf("missing structured events not reported: %q", diagnostics)
	}
}

func TestMetricsFixtureWaitsForMetadataAfterSummary(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_PROJECT_CI_METRICS_DIR", state)
	entered, release, metadataFinished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	metadata := func(root, dir string) Metadata {
		close(entered)
		<-release
		defer close(metadataFinished)
		return collectMetadata(root, dir)
	}
	root, ok := findProjectRoot()
	if !ok {
		t.Fatal("project root not found")
	}
	id := strings.Repeat("a", 32)
	now := time.Now().UTC()
	c := newCollectorWithMetadata(root, "unit", id, now, metadata)
	trackFixtureCollector(t, c)
	_ = c.finish(testRecord(id, now))
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("metadata did not start")
	}
	_, _ = awaitRecord(t, state)
	select {
	case <-c.done:
	case <-time.After(2 * time.Second):
		t.Fatal("writer did not finish")
	}
	select {
	case <-metadataFinished:
		t.Fatal("metadata finished before release")
	default:
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := waitFixtureCollector(canceled, c); !errors.Is(err, context.Canceled) {
		t.Fatalf("fixture wait ignored active metadata: %v", err)
	}
	// The deferred release runs before the fixture cleanup waits on metadata.
}

func TestMetricsActualGoFixtureHidesPassingLogOnPackageFailure(t *testing.T) {
	root, ok := findProjectRoot()
	if !ok {
		t.Fatal("project root not found")
	}
	tmp := filepath.Join(root, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(tmp, "cimetrics-output-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "fixture_test.go")
	t.Cleanup(func() {
		entries, e := os.ReadDir(dir)
		if e != nil {
			t.Errorf("fixture inspection: %v", e)
			return
		}
		if len(entries) != 1 || entries[0].Name() != "fixture_test.go" {
			t.Errorf("unexpected fixture files; preserved: %v", entries)
			return
		}
		if e = os.Remove(file); e != nil {
			t.Errorf("fixture file cleanup: %v", e)
			return
		}
		if e = os.Remove(dir); e != nil {
			t.Errorf("fixture directory cleanup: %v", e)
		}
	})
	source := `package fixture
import "testing"
func TestPass(t *testing.T) { t.Log("passing-fixture-secret") }
func TestFail(t *testing.T) { t.Error("expected-fixture-diagnostic") }
`
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, source); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DVA_PROJECT_CI_METRICS_DIR", state)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOSUMDB", "off")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var out, stderr bytes.Buffer
	err = observedRun(t, ctx, []string{"go", "test", "-json", "-count=1", "-timeout=15s", dir}, &out, &stderr)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() == 0 {
		t.Fatalf("fixture must fail: %v; %s", err, stderr.String())
	}
	if strings.Contains(out.String(), "passing-fixture-secret") || !strings.Contains(out.String(), "expected-fixture-diagnostic") {
		t.Fatalf("Go fixture output failed privacy/diagnostics contract: %q", out.String())
	}
	rec, b := awaitRecord(t, state)
	if rec.Outcome != "failed" || strings.Contains(string(b), "passing-fixture-secret") {
		t.Fatalf("fixture summary lost result or leaked: %+v %s", rec, b)
	}
	paths, err := filepath.Glob(filepath.Join(state, "*", "*.events.jsonl"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("progress files: %v %v", paths, err)
	}
	progress, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(progress, []byte("passing-fixture-secret")) {
		t.Fatal("progress leaked passing fixture output")
	}
}

func TestUnfinishedNoticeUsesBoundedSafeLabels(t *testing.T) {
	p := NewParser(map[string]map[string]bool{"pkg": {"TestVisible": true}}, nil)
	for i := range 8 {
		_, _ = fmt.Fprintf(p, "{\"Action\":\"run\",\"Package\":\"pkg\",\"Test\":\"TestVisible/private-%d\"}\n", i)
	}
	p.Finish()
	var out bytes.Buffer
	reportUnfinished(&out, "sample", p.Snapshot())
	line := out.String()
	if !strings.Contains(line, "measurement=sample unfinished=8 shown=5") || strings.Count(line, "TestVisible/") != 5 || strings.Contains(line, "private") {
		t.Fatalf("unexpected summary: %q", line)
	}
	out.Reset()
	reportUnfinished(&out, "sample", Snapshot{FailedPackageEvents: 2, IncompleteCount: 1})
	if !strings.Contains(out.String(), "measurement=sample failed_package_events=2\n") || !strings.Contains(out.String(), "measurement=sample unfinished=1 shown=0") {
		t.Fatalf("both notices: %q", out.String())
	}
	out.Reset()
	reportUnfinished(&out, "sample", Snapshot{FailedPackageEvents: 1})
	if strings.Contains(out.String(), "unfinished=") {
		t.Fatalf("unexpected unfinished notice: %q", out.String())
	}
	out.Reset()
	reportUnfinished(&out, "sample", Snapshot{})
	if out.Len() != 0 {
		t.Fatal("reported nonexistent open events")
	}
}

func TestPreloadedNamesScopedToProject(t *testing.T) {
	names := &testNames{root: "project", ready: make(chan struct{}), allowed: map[string]map[string]bool{"pkg": {"TestKnown": true}}}
	close(names.ready)
	ctx := context.WithValue(t.Context(), testNamesKey{}, names)
	for range 2 {
		allowed, _ := namesForRoot(ctx, "project").wait(ctx)
		if !allowed["pkg"]["TestKnown"] {
			t.Fatal("shared scan unavailable")
		}
	}
	if allowed, _ := namesForRoot(ctx, t.TempDir()).wait(ctx); allowed != nil {
		t.Fatal("used another project's test names")
	}
}

func TestAllowedTestsStatus(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	names := &testNames{root: "project", ready: make(chan struct{})}
	ctx = context.WithValue(ctx, testNamesKey{}, names)
	cancel()
	if _, status := namesForRoot(ctx, "project").wait(ctx); status != "canceled" {
		t.Fatalf("got %s", status)
	}
	names.err = errors.New("sensitive detail")
	close(names.ready)
	if _, status := names.wait(t.Context()); status != "error" {
		t.Fatalf("got %s", status)
	}
}

func TestObservedWriterKeepsCompletedFailure(t *testing.T) {
	w := &observedWriter{out: failOutput{}}
	if _, err := w.Write([]byte("x")); err == nil {
		t.Fatal("missing write error")
	}
	if err := w.failure(); err == nil || !strings.Contains(err.Error(), "fixture output failure") {
		t.Fatalf("failure = %v", err)
	}
}
