//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

type queueFixture struct {
	root, state, resource, policy, counter string
}

// newQueueFixture makes a committed Git root, so input attestation is available,
// plus separate receipt, resource and counter locations outside the root.
func newQueueFixture(t *testing.T) queueFixture {
	t.Helper()
	t.Setenv("DVA_RESOURCE_SUPERVISED", "")
	t.Setenv("DVA_RESOURCE_POLICY", "")
	t.Setenv(parentRunEnv, "")
	t.Setenv(config.CICompositionEnv, "")
	os.Unsetenv(config.CICompositionEnv)
	old := queuePoll
	queuePoll = 20 * time.Millisecond
	t.Cleanup(func() { queuePoll = old })
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := runGit(root, "init", "-q"); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "input"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "input"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "init"}} {
		if err := runGit(root, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	outside := t.TempDir()
	f := queueFixture{root: root, state: t.TempDir(), resource: filepath.Join(outside, "resource"), policy: filepath.Join(outside, "policy.json"), counter: filepath.Join(outside, "runs")}
	data := `{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m","worker_limits":{"heavy":4,"light":1}}`
	if err := os.WriteFile(f.policy, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

// options runs one step that appends a line to the counter file, so a test can
// count real executions, after sleeping long enough for requests to overlap.
func (f queueFixture) options(step string) Options {
	run := "sleep 0.3; echo run >> '" + f.counter + "'; " + step
	return Options{Root: f.root, ProfileName: "full", StateDir: f.state, lockDirectory: f.state, resourceDirectory: f.resource,
		Env:     append(hostEnvironment(), "DVA_RESOURCE_POLICY="+f.policy),
		Profile: config.CIProfile{Timeout: "10s", MaxParallel: 1, Admission: &config.CIAdmission{Class: "heavy", Priority: "normal", WaitTimeout: "10s"}, Steps: []config.CIStep{{Name: "x", Run: run}}}}
}

// hostEnvironment is the test process environment without DVA settings, so a
// developer's own resource policy or run markers cannot leak into a fixture.
func hostEnvironment() []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "DVA_") {
			env = append(env, e)
		}
	}
	return env
}

func (f queueFixture) executions(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(f.counter)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "run\n")
}

type queuedResult struct {
	report Report
	err    error
}

func runConcurrently(n int, opts Options, wait time.Duration) []queuedResult {
	results := make([]queuedResult, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			// Stagger starts so the first request reliably leads.
			time.Sleep(time.Duration(i) * 30 * time.Millisecond)
			r, err := RunQueued(context.Background(), opts, wait)
			results[i] = queuedResult{r, err}
		})
	}
	wg.Wait()
	return results
}

func TestRunQueuedIdenticalRequestsShareOneExecution(t *testing.T) {
	f := newQueueFixture(t)
	results := runConcurrently(5, f.options("true"), 30*time.Second)
	if got := f.executions(t); got != 1 {
		t.Fatalf("executions = %d, want 1", got)
	}
	leaders := 0
	for i, r := range results {
		if r.err != nil || r.report.Status != "succeeded" || r.report.Queue == nil {
			t.Fatalf("request %d: %+v %v", i, r.report, r.err)
		}
		if r.report.ID != results[0].report.ID {
			t.Fatalf("request %d got run %s, want %s", i, r.report.ID, results[0].report.ID)
		}
		if r.report.Queue.Role == "leader" {
			leaders++
		} else if r.report.Queue.Role != "joined" {
			t.Fatalf("request %d role %q", i, r.report.Queue.Role)
		}
	}
	if leaders != 1 {
		t.Fatalf("leaders = %d, want 1", leaders)
	}
	receipts, err := Status(f.state)
	if err != nil || len(receipts) != 1 {
		t.Fatalf("receipts = %+v %v, want only the leader's", receipts, err)
	}
	b, err := os.ReadFile(filepath.Join(f.state, results[0].report.ID+".json"))
	if err != nil || strings.Contains(string(b), `"queue"`) {
		t.Fatalf("receipt must not carry the queue observation: %s %v", b, err)
	}
}

func TestRunQueuedJoinedFailureKeepsTheFailure(t *testing.T) {
	f := newQueueFixture(t)
	results := runConcurrently(2, f.options("exit 3"), 30*time.Second)
	if got := f.executions(t); got != 1 {
		t.Fatalf("executions = %d, want 1", got)
	}
	for i, r := range results {
		if r.err == nil || r.report.Status != "failed" {
			t.Fatalf("request %d must fail like the shared run: %+v %v", i, r.report, r.err)
		}
	}
}

func TestRunQueuedWaitsForANonQueuedRootHolder(t *testing.T) {
	f := newQueueFixture(t)
	held, _, err := waitLock(context.Background(), f.state, "root", f.root)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		releaseLock(held)
	}()
	r, err := RunQueued(context.Background(), f.options("true"), 30*time.Second)
	if err != nil || r.Status != "succeeded" || r.Queue == nil || r.Queue.Role != "leader" {
		t.Fatalf("queued run did not wait for the root: %+v %v", r, err)
	}
}

func TestRunQueuedWaitBudgetEndsOnlyThisRequest(t *testing.T) {
	f := newQueueFixture(t)
	held, _, err := waitLock(context.Background(), f.state, "queue", f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	_, err = RunQueued(context.Background(), f.options("true"), 150*time.Millisecond)
	if !errors.Is(err, ErrQueueWait) {
		t.Fatalf("err = %v, want ErrQueueWait", err)
	}
	if got := f.executions(t); got != 0 {
		t.Fatalf("executions = %d, want 0", got)
	}
}

// A leader that dies leaves "pending": the next request must run, not join.
func TestRunQueuedRunsAfterAnUnfinishedLeader(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	a, err := fingerprint(context.Background(), f.root)
	if err != nil || !a.Available {
		t.Fatalf("attestation: %+v %v", a, err)
	}
	receipts, err := canonicalPath(f.state)
	if err != nil {
		t.Fatal(err)
	}
	key, err := flightKey(f.root, receipts, opts, a.Before)
	if err != nil {
		t.Fatal(err)
	}
	held, _, err := waitLock(context.Background(), f.state, "flight", key)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFlight(held, "pending"); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		releaseLock(held)
	}()
	r, err := RunQueued(context.Background(), opts, 30*time.Second)
	if err != nil || r.Status != "succeeded" || r.Queue.Role != "leader" || f.executions(t) != 1 {
		t.Fatalf("request must run itself: %+v %v", r, err)
	}
}

// A finished run on other inputs is not this request's verdict.
func TestRunQueuedRunsWhenInputsChangedAfterTheSharedRun(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	first, err := RunQueued(context.Background(), opts, 30*time.Second)
	if err != nil || first.Status != "succeeded" {
		t.Fatalf("first: %+v %v", first, err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "input"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := RunQueued(context.Background(), opts, 30*time.Second)
	if err != nil || second.Queue.Role != "leader" || second.ID == first.ID || f.executions(t) != 2 {
		t.Fatalf("changed inputs must run again: %+v %v", second, err)
	}
}

func TestJoinFlightRefusesAReceiptForOtherInputs(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	id := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	r := Report{ID: id, Root: f.root, Profile: "full", Status: "succeeded", StartedAt: time.Now(), FinishedAt: time.Now(), Attestation: Attestation{Available: true, Before: "other", After: "other"}}
	if err := writeReport(f.state, r); err != nil {
		t.Fatal(err)
	}
	held, _, err := waitLock(context.Background(), f.state, "flight", "test")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	if err := writeFlight(held, "done "+id); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := joinFlight(context.Background(), held, f.state, f.root, opts); err != nil || ok {
		t.Fatalf("joined a receipt for other inputs: ok=%v err=%v", ok, err)
	}
}

func TestRunQueuedRefusals(t *testing.T) {
	f := newQueueFixture(t)
	noAdmission := f.options("true")
	noAdmission.Profile.Admission = nil
	noPolicy := f.options("true")
	noPolicy.Env = hostEnvironment()
	nested := f.options("true")
	nested.Env = append(nested.Env, parentRunEnv+"=x")
	composed := f.options("true")
	composed.Env = append(composed.Env, config.CICompositionEnv+"=x")
	for name, tc := range map[string]struct {
		opts Options
		wait time.Duration
		want string
	}{
		"no wait":      {f.options("true"), 0, "positive wait"},
		"no admission": {noAdmission, time.Second, "declare admission"},
		"no policy":    {noPolicy, time.Second, "DVA_RESOURCE_POLICY"},
		"nested":       {nested, time.Second, "inside another dva ci run"},
		"composed":     {composed, time.Second, "composed child"},
	} {
		if _, err := RunQueued(context.Background(), tc.opts, tc.wait); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	if got := f.executions(t); got != 0 {
		t.Fatalf("a refused request executed: %d", got)
	}
}
