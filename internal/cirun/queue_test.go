//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

type queueFixture struct {
	root, state, resource, policy, counter string
	schedule                               *Schedule
}

// request is a synchronous queued request for root with the fixture schedule.
func (f queueFixture) request(root string, wait time.Duration) QueueRequest {
	return QueueRequest{Wait: wait, Schedule: f.schedule, Key: KeySource{ConfigFile: filepath.Join(root, "dva.yml")}}
}

// worktree adds a second worktree of the fixture repository on the same HEAD.
func (f queueFixture) worktree(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	if err := runGit(f.root, "worktree", "add", "-q", "--detach", other, "HEAD"); err != nil {
		t.Fatalf("git worktree add: %v", err)
	}
	// Git records only the executable bit, but the input fingerprint hashes the
	// whole mode, so worktrees join only when their permissions match. The
	// fixture wrote 0600 files; checkout used the umask.
	for _, name := range []string{"input", "dva.yml"} {
		info, err := os.Stat(filepath.Join(f.root, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(other, name), info.Mode().Perm()); err != nil {
			t.Fatal(err)
		}
	}
	return other
}

// gateReached makes at the queue clock and returns a channel closed when a
// request first consults the gate, that is, once it is keyed and waiting.
// Holders release relative to it, so a slow host keying a request does not
// consume the hold.
func gateReached(at func() time.Time) <-chan struct{} {
	reached := make(chan struct{})
	var once sync.Once
	queueNow = func() time.Time {
		once.Do(func() { close(reached) })
		return at()
	}
	return reached
}

// syncRekey is the key function the synchronous path hands joinFlight: the
// request keyed again from the waiting root.
func syncRekey(root string, opts Options, source KeySource) func(Attestation) (RequestKey, error) {
	return func(a Attestation) (RequestKey, error) {
		return requestKey(context.Background(), root, opts, source, a)
	}
}

// key is the flight key of a request from root with opts.
func (f queueFixture) key(t *testing.T, root string, opts Options) string {
	t.Helper()
	a, err := fingerprint(context.Background(), root)
	if err != nil || !a.Available {
		t.Fatalf("attestation: %+v %v", a, err)
	}
	k, err := requestKey(context.Background(), root, opts, KeySource{ConfigFile: filepath.Join(root, "dva.yml")}, a)
	if err != nil {
		t.Fatal(err)
	}
	d, err := k.Digest()
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// newQueueFixture makes a committed Git root, so input attestation is available,
// plus separate receipt, resource and counter locations outside the root.
func idleDeviceFixture(t *testing.T) {
	t.Helper()
	oldProbe := pressureProbe
	pressureProbe = func(context.Context) (string, bool) { return "", false }
	t.Cleanup(func() { pressureProbe = oldProbe })
}

func newQueueFixture(t *testing.T) queueFixture {
	t.Helper()
	idleDeviceFixture(t)
	t.Setenv("DVA_RESOURCE_SUPERVISED", "")
	t.Setenv("DVA_RESOURCE_POLICY", "")
	t.Setenv(parentRunEnv, "")
	for _, name := range []string{config.CICompositionEnv, deadline.Env, deadline.BudgetEnv, ScheduleEnv} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	oldPoll, oldGate, oldNow, oldSample, oldBudget := queuePoll, gatePoll, queueNow, sampleHost, queueBudget
	queuePoll, gatePoll = 20*time.Millisecond, 20*time.Millisecond
	open := kst(t, "03:00")
	queueNow = func() time.Time { return open }
	sampleHost = func() HostSample { return idleHost }
	t.Cleanup(func() {
		queuePoll, gatePoll, queueNow, sampleHost, queueBudget = oldPoll, oldGate, oldNow, oldSample, oldBudget
	})
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := runGit(root, "init", "-q"); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	for name, data := range map[string]string{"input": "one\n", "dva.yml": "ci: {}\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"add", "input", "dva.yml"}, {"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "-m", "init"}} {
		if err := runGit(root, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	outside := t.TempDir()
	f := queueFixture{root: root, state: t.TempDir(), resource: filepath.Join(outside, "resource"), policy: filepath.Join(outside, "policy.json"), counter: filepath.Join(outside, "runs"), schedule: mustSchedule(t, adrSchedule)}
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

func runConcurrently(f queueFixture, n int, opts Options, wait time.Duration) []queuedResult {
	results := make([]queuedResult, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			// Stagger starts so the first request reliably leads.
			time.Sleep(time.Duration(i) * 30 * time.Millisecond)
			r, err := RunQueued(context.Background(), opts, f.request(opts.Root, wait))
			results[i] = queuedResult{r, err}
		})
	}
	wg.Wait()
	return results
}

func TestRunQueuedIdenticalRequestsShareOneExecution(t *testing.T) {
	f := newQueueFixture(t)
	results := runConcurrently(f, 5, f.options("true"), 30*time.Second)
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
	results := runConcurrently(f, 2, f.options("exit 3"), 30*time.Second)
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
	open := kst(t, "03:00")
	reached := gateReached(func() time.Time { return open })
	go func() {
		<-reached
		time.Sleep(300 * time.Millisecond)
		releaseLock(held)
	}()
	r, err := RunQueued(context.Background(), f.options("true"), f.request(f.root, 30*time.Second))
	if err != nil || r.Status != "succeeded" || r.Queue == nil || r.Queue.Role != "leader" {
		t.Fatalf("queued run did not wait for the root: %+v %v", r, err)
	}
	if waited, err := time.ParseDuration(r.Queue.Waited); err != nil || waited < 250*time.Millisecond {
		t.Fatalf("waited %q, want at least the holder's 300ms", r.Queue.Waited)
	}
}

// A request that found the root busy and then waits out its budget at the
// gate ran nothing: it must not return the outside run's busy report.
func TestRunQueuedBudgetAfterBusyReturnsNoOtherRun(t *testing.T) {
	f := newQueueFixture(t)
	held, _, err := waitLock(context.Background(), f.state, "root", f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	open, focus := kst(t, "03:00"), kst(t, "10:00")
	// The budget ends on the third gate read, not after elapsed time, so the
	// request always reaches the wait that follows the busy run however long
	// Run took on this machine. The real timeout stays as a backstop: a
	// regression that never reaches that read fails after it instead of hanging.
	var endBudget context.CancelFunc
	queueBudget = func(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithTimeout(parent, d)
		endBudget = cancel
		return ctx, cancel
	}
	var calls atomic.Int32
	// The first gate wait and the start check pass; Run then finds the root
	// busy. The next wait reads the focus window, which holds the request, and
	// the budget ends there.
	queueNow = func() time.Time {
		if calls.Add(1) <= 2 {
			return open
		}
		endBudget()
		return focus
	}
	r, err := RunQueued(context.Background(), f.options("true"), f.request(f.root, time.Minute))
	if !errors.Is(err, ErrQueueWait) {
		t.Fatalf("err = %v, want ErrQueueWait", err)
	}
	// The third read ends the budget; the gate may still sample once more
	// before it sees that, so only reaching the third read is required.
	if calls.Load() < 3 {
		t.Fatalf("the budget did not end at the wait after the busy run (%d gate reads)", calls.Load())
	}
	if r.ID != "" || r.Status != "" {
		t.Fatalf("report %+v names a run this request did not start", r)
	}
}

func TestRunQueuedWaitBudgetEndsOnlyThisRequest(t *testing.T) {
	f := newQueueFixture(t)
	held, _, err := waitLock(context.Background(), f.state, "queue", f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	_, err = RunQueued(context.Background(), f.options("true"), f.request(f.root, 150*time.Millisecond))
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
	key := f.key(t, f.root, opts)
	held, _, err := waitLock(context.Background(), f.state, "flight", key)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFlight(held, flightRecord{State: "pending"}); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		releaseLock(held)
	}()
	r, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
	if err != nil || r.Status != "succeeded" || r.Queue.Role != "leader" || f.executions(t) != 1 {
		t.Fatalf("request must run itself: %+v %v", r, err)
	}
}

// A finished run on other inputs is not this request's verdict.
func TestRunQueuedRunsWhenInputsChangedAfterTheSharedRun(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	first, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
	if err != nil || first.Status != "succeeded" {
		t.Fatalf("first: %+v %v", first, err)
	}
	if err := os.WriteFile(filepath.Join(f.root, "input"), []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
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
	profile, err := resolvedProfileDigest(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFlight(held, flightRecord{State: "done", Receipt: filepath.Join(f.state, id+".json"), Profile: profile}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := joinFlight(context.Background(), held, f.root, opts, profile, time.Now().Add(-time.Minute), syncRekey(f.root, opts, f.request(f.root, 0).Key), f.key(t, f.root, opts)); err != nil || ok {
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
	noAdmissionWait := f.options("true")
	noAdmissionWait.Profile.Admission.WaitTimeout = ""
	noSchedule := f.request(f.root, time.Second)
	noSchedule.Schedule = nil
	tightAging := filepath.Join(t.TempDir(), "policy.json")
	if err := os.WriteFile(tightAging, []byte(`{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"31s","worker_limits":{"heavy":4,"light":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	agingPolicy := f.options("true")
	agingPolicy.Env = append(hostEnvironment(), "DVA_RESOURCE_POLICY="+tightAging)
	// 17h + 10s wait + 5s grace exceeds the 17h a KST start can have.
	neverFits := f.options("true")
	neverFits.Profile.Timeout = "17h"
	for name, tc := range map[string]struct {
		opts Options
		req  QueueRequest
		want string
	}{
		"no wait":           {f.options("true"), f.request(f.root, 0), "positive duration"},
		"no schedule":       {f.options("true"), noSchedule, ScheduleEnv},
		"no admission":      {noAdmission, f.request(f.root, time.Second), "declare admission"},
		"no policy":         {noPolicy, f.request(f.root, time.Second), "DVA_RESOURCE_POLICY"},
		"nested":            {nested, f.request(f.root, time.Second), "inside another dva ci run"},
		"composed":          {composed, f.request(f.root, time.Second), "composed child"},
		"no admission wait": {noAdmissionWait, f.request(f.root, time.Second), "wait_timeout"},
		"try_wait vs aging": {agingPolicy, f.request(f.root, time.Second), "aging_interval"},
		"heavy never fits":  {neverFits, f.request(f.root, time.Second), "cannot start before its wait ends"},
	} {
		if _, err := RunQueued(context.Background(), tc.opts, tc.req); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", name, err, tc.want)
		}
	}
	if got := f.executions(t); got != 0 {
		t.Fatalf("a refused request executed: %d", got)
	}
}

// Two worktrees of one repository on one HEAD run an identical request once.
func TestRunQueuedSharesAcrossWorktrees(t *testing.T) {
	f := newQueueFixture(t)
	other := f.worktree(t)
	open := kst(t, "03:00")
	reached := gateReached(func() time.Time { return open })
	results := make([]queuedResult, 2)
	var wg sync.WaitGroup
	for i, root := range []string{f.root, other} {
		wg.Go(func() {
			if i > 0 {
				<-reached
			}
			opts := f.options("sleep 3")
			opts.Root = root
			r, err := RunQueued(context.Background(), opts, f.request(root, 30*time.Second))
			results[i] = queuedResult{r, err}
		})
	}
	wg.Wait()
	if got := f.executions(t); got != 1 {
		t.Fatalf("executions = %d, want 1", got)
	}
	if results[0].err != nil || results[1].err != nil || results[0].report.Queue.Role != "leader" || results[1].report.Queue.Role != "joined" || results[1].report.ID != results[0].report.ID || results[1].report.Queue.Key != results[0].report.Queue.Key {
		t.Fatalf("worktrees did not share: %+v", results)
	}
}

func TestRunQueuedGateHoldsHeavyInFocus(t *testing.T) {
	f := newQueueFixture(t)
	focus := kst(t, "10:00")
	queueNow = func() time.Time { return focus }
	_, err := RunQueued(context.Background(), f.options("true"), f.request(f.root, 150*time.Millisecond))
	if !errors.Is(err, ErrQueueWait) || !strings.Contains(err.Error(), "focus window") {
		t.Fatalf("err = %v, want ErrQueueWait naming the focus window", err)
	}
	if got := f.executions(t); got != 0 {
		t.Fatalf("executions = %d, want 0", got)
	}
	light := f.options("true")
	light.Profile.Admission.Class = "light"
	if r, err := RunQueued(context.Background(), light, f.request(f.root, 30*time.Second)); err != nil || r.Status != "succeeded" {
		t.Fatalf("light work must start in focus: %+v %v", r, err)
	}
}

func TestRunQueuedStartsWhenTheGateOpens(t *testing.T) {
	f := newQueueFixture(t)
	var mu sync.Mutex
	now := kst(t, "10:00")
	reached := gateReached(func() time.Time { mu.Lock(); defer mu.Unlock(); return now })
	go func() {
		<-reached
		time.Sleep(200 * time.Millisecond)
		mu.Lock()
		now = kst(t, "03:00")
		mu.Unlock()
	}()
	r, err := RunQueued(context.Background(), f.options("true"), f.request(f.root, 30*time.Second))
	if err != nil || r.Status != "succeeded" {
		t.Fatalf("held request did not start: %+v %v", r, err)
	}
	if waited, _ := time.ParseDuration(r.Queue.Waited); waited < 150*time.Millisecond {
		t.Fatalf("waited %s, want the gate hold", r.Queue.Waited)
	}
}

func TestRunQueuedRefusesAnExpiredDeadline(t *testing.T) {
	f := newQueueFixture(t)
	t.Setenv(deadline.Env, time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano))
	_, err := RunQueued(context.Background(), f.options("true"), f.request(f.root, 30*time.Second))
	if _, ok := errors.AsType[*deadline.ExpiredError](err); !ok {
		t.Fatalf("err = %v, want ExpiredError", err)
	}
	if got := f.executions(t); got != 0 {
		t.Fatalf("executions = %d, want 0", got)
	}
}

// A waiter whose DVA_DEADLINE ends while it waits on a flight reports the
// deadline, not a queue wait, and never takes the leader's result.
func TestRunQueuedWaiterStopsAtItsDeadline(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	held, _, err := waitLock(context.Background(), f.state, "flight", f.key(t, f.root, opts))
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	t.Setenv(deadline.Env, time.Now().Add(2*time.Second).UTC().Format(time.RFC3339Nano))
	_, err = RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
	if _, ok := errors.AsType[*deadline.ExceededError](err); !ok || errors.Is(err, ErrQueueWait) {
		t.Fatalf("err = %v, want the DVA_DEADLINE cause", err)
	}
}

// A timed-out leader is no verdict: the waiter runs the profile itself.
func TestRunQueuedRunsAfterATimedOutLeader(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("sleep 5")
	opts.Profile.Timeout = "1s"
	results := runConcurrently(f, 2, opts, 30*time.Second)
	for i, r := range results {
		if r.report.Status != "timed_out" || r.report.Queue == nil || r.report.Queue.Role != "leader" {
			t.Fatalf("request %d: %+v %v", i, r.report, r.err)
		}
	}
	if results[0].report.ID == results[1].report.ID {
		t.Fatal("the waiter joined a timed-out run")
	}
}

// A canceled leader is no verdict either.
func TestRunQueuedRunsAfterACanceledLeader(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	ctx, cancel := context.WithCancel(context.Background())
	leader := make(chan queuedResult, 1)
	go func() {
		r, err := RunQueued(ctx, opts, f.request(f.root, 30*time.Second))
		leader <- queuedResult{r, err}
	}()
	time.Sleep(100 * time.Millisecond)
	waiter := make(chan queuedResult, 1)
	go func() {
		r, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
		waiter <- queuedResult{r, err}
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	l, w := <-leader, <-waiter
	if l.report.Status == "succeeded" {
		t.Fatalf("leader was not canceled: %+v", l.report)
	}
	if w.err != nil || w.report.Status != "succeeded" || w.report.Queue.Role != "leader" || w.report.ID == l.report.ID {
		t.Fatalf("waiter must run itself: %+v %v", w.report, w.err)
	}
}

// A run that finished before the request arrived was not in flight for it.
func TestRunQueuedDoesNotJoinARunThatFinishedEarlier(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	first, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
	if err != nil || first.Status != "succeeded" {
		t.Fatalf("first: %+v %v", first, err)
	}
	// Hold the flight lock without writing "pending", as a holder that died
	// before writing would: the record still names the first run.
	held, _, err := waitLock(context.Background(), f.state, "flight", f.key(t, f.root, opts))
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		releaseLock(held)
	}()
	second, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
	if err != nil || second.Queue.Role != "leader" || second.ID == first.ID || f.executions(t) != 2 {
		t.Fatalf("an earlier run was joined: %+v %v", second, err)
	}
}

// A declared shared lock held outside the queue is waited for, not busy.
func TestRunQueuedWaitsForAResourceHolder(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	opts.Profile.Locks = []string{"db"}
	held, _, err := waitLock(context.Background(), f.state, "resource", "db")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		releaseLock(held)
	}()
	r, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
	if err != nil || r.Status != "succeeded" {
		t.Fatalf("queued run did not wait for the resource: %+v %v", r, err)
	}
}

// A waiter keys itself again when it joins: an env_file that changed while it
// waited makes it run the profile itself. The env file is outside the worktree,
// so only the key, not the Git digest, sees the change.
func TestJoinFlightKeysTheRequestAgain(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	env := filepath.Join(t.TempDir(), "x.env")
	if err := os.WriteFile(env, []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := f.request(f.root, 30*time.Second)
	req.Key.EnvFiles = []EnvFileLocation{{Path: env, Present: true}}
	leader, err := RunQueued(context.Background(), opts, req)
	if err != nil || leader.Status != "succeeded" {
		t.Fatalf("leader: %+v %v", leader, err)
	}
	held, _, err := waitLock(context.Background(), f.state, "flight", "rekey")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	profile, err := resolvedProfileDigest(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFlight(held, flightRecord{State: "done", Receipt: filepath.Join(f.state, leader.ID+".json"), Profile: profile}); err != nil {
		t.Fatal(err)
	}
	join := func() bool {
		t.Helper()
		_, ok, err := joinFlight(context.Background(), held, f.root, opts, profile, leader.StartedAt, syncRekey(f.root, opts, req.Key), leader.Queue.Key)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !join() {
		t.Fatal("an unchanged request did not join")
	}
	if err := os.WriteFile(env, []byte("A=2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if join() {
		t.Fatal("joined after the env_file changed")
	}
}

// A leader whose HEAD moves while it waits at the gate runs another commit with
// the same subtree. It must leave its flight record pending, not offer it.
func TestRunQueuedLeaderWithAMovedHeadDoesNotOfferItsRun(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	open := kst(t, "03:00")
	var once sync.Once
	queueNow = func() time.Time {
		once.Do(func() {
			if err := runGit(f.root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "moved"); err != nil {
				t.Errorf("move HEAD: %v", err)
			}
		})
		return open
	}
	leader, err := RunQueued(context.Background(), opts, f.request(f.root, 30*time.Second))
	if err != nil || leader.Status != "succeeded" || leader.Queue == nil {
		t.Fatalf("leader: %+v %v", leader, err)
	}
	flight, _, err := waitLock(context.Background(), f.state, "flight", leader.Queue.Key)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(flight)
	record, err := readFlight(flight)
	if err != nil {
		t.Fatal(err)
	}
	if record.State != "pending" {
		t.Fatalf("flight record %+v; a run of another commit was offered", record)
	}
}

// A subdirectory root fingerprints only its subtree, so a receipt from another
// commit can carry the same Before. Head in the key must still refuse it.
func TestJoinFlightRefusesAReceiptOfAnotherCommit(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	req := f.request(f.root, 30*time.Second)
	leader, err := RunQueued(context.Background(), opts, req)
	if err != nil || leader.Status != "succeeded" || leader.Attestation.Commit == "" {
		t.Fatalf("leader: %+v %v", leader, err)
	}
	held, _, err := waitLock(context.Background(), f.state, "flight", "commit")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseLock(held)
	profile, err := resolvedProfileDigest(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeFlight(held, flightRecord{State: "done", Receipt: filepath.Join(f.state, leader.ID+".json"), Profile: profile}); err != nil {
		t.Fatal(err)
	}
	join := func() bool {
		t.Helper()
		_, ok, err := joinFlight(context.Background(), held, f.root, opts, profile, leader.StartedAt, syncRekey(f.root, opts, req.Key), leader.Queue.Key)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !join() {
		t.Fatal("the receipt of the keyed commit did not join")
	}
	other := leader
	other.Queue = nil
	other.Attestation.Commit = strings.Repeat("0", len(leader.Attestation.Commit))
	if err := writeReport(f.state, other); err != nil {
		t.Fatal(err)
	}
	if join() {
		t.Fatal("joined a receipt of another commit with the same subtree")
	}
}

// DVA_DEADLINE ends a request the gate holds with the deadline, not a queue wait.
func TestRunQueuedDeadlineEndsAGateHold(t *testing.T) {
	f := newQueueFixture(t)
	focus := kst(t, "10:00")
	queueNow = func() time.Time { return focus }
	t.Setenv(deadline.Env, time.Now().Add(2*time.Second).UTC().Format(time.RFC3339Nano))
	_, err := RunQueued(context.Background(), f.options("true"), f.request(f.root, 30*time.Second))
	if _, ok := errors.AsType[*deadline.ExceededError](err); !ok || errors.Is(err, ErrQueueWait) {
		t.Fatalf("err = %v, want the DVA_DEADLINE cause", err)
	}
	if got := f.executions(t); got != 0 {
		t.Fatalf("executions = %d, want 0", got)
	}
}
