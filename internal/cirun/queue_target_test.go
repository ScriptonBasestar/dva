//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const developTracking = "refs/remotes/origin/develop"

// targetFixture is a primary checkout on master, whose dva.yml does not know
// queue_target, beside linked worktrees that hold the integrated config. Each
// checkout has its own copy of the ignored, declared env file.
type targetFixture struct {
	intakeFixture
	dev string
}

func newTargetFixture(t *testing.T) targetFixture {
	t.Helper()
	old := "env_file:\n  - {path: .env}\n" + intakeConfig
	f := targetFixture{intakeFixture: newIntakeFixture(t, map[string]string{"dva.yml": old, ".gitignore": ".env\n"})}
	f.git(t, f.root, "branch", "-M", "master")
	writeIntakeFile(t, filepath.Join(f.root, ".env"), "TOKEN=one\n")
	f.dev = f.worktree(t, "develop", "HEAD")
	spec := strings.Replace(old, "ci:\n", "ci:\n  queue_target: develop\n", 1)
	spec = strings.Replace(spec, "    full:\n", "    full:\n      queue_policy: latest-pending\n", 1)
	writeTreeFile(t, filepath.Join(f.dev, "dva.yml"), spec)
	commitIntakeFixture(t, f.dev, "enable target group")
	return f
}

func (f targetFixture) git(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := runGit(dir, args...); err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
}

// worktree adds a linked worktree on a new branch at start.
func (f targetFixture) worktree(t *testing.T, branch, start string) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(parent, "linked")
	f.git(t, f.root, "worktree", "add", "-q", "-b", branch, dir, start)
	writeIntakeFile(t, filepath.Join(dir, ".env"), "TOKEN=one\n")
	return dir
}

func (f targetFixture) commit(t *testing.T, dir, label string) string {
	t.Helper()
	writeTreeFile(t, filepath.Join(dir, "src/input"), label+"\n")
	commitIntakeFixture(t, dir, label)
	return headOf(t, dir)
}

// integrate moves only the local tracking ref, as a push or a fetch does.
func (f targetFixture) integrate(t *testing.T, head string) {
	t.Helper()
	f.git(t, f.root, "update-ref", developTracking, head)
}

func (f targetFixture) record(t *testing.T, id string) QueueRequestRecord {
	t.Helper()
	rec, err := f.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func (f targetFixture) recorded(t *testing.T, in IntakeRequest) QueueRequestRecord {
	t.Helper()
	res := f.submit(t, in)
	if res.Intake != IntakeRecorded || res.Detail != "" {
		t.Fatalf("submit %+v = %+v, want recorded", in, res)
	}
	return *res.Record
}

// seedPending recreates a backlog admitted before the one-optional-heavy
// limit. Resolve the real pinned inputs in an empty store, then load the row.
func (f targetFixture) seedPending(t *testing.T, in IntakeRequest) QueueRequestRecord {
	t.Helper()
	dest := f.store
	f.store = newTestStore(t)
	row := f.recorded(t, in)
	if err := dest.writeRecord(row); err != nil {
		t.Fatal(err)
	}
	return row
}

func (f targetFixture) wantReplaced(t *testing.T, id, by string) {
	t.Helper()
	got := f.record(t, id)
	if got.State != RequestCancelled || got.Reason != "superseded" || got.SupersededBy != by {
		t.Fatalf("request %s = %+v, want superseded by %s", id, got, by)
	}
}

func TestTargetGroupReplacesAcrossWorktrees(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	first := f.recorded(t, IntakeRequest{Head: a})
	if got := first.Replacement(); !got.Enabled || got.Group != "target" || got.Name != "origin/develop" || got.Reason != "" || got.RetainedBy != "" {
		t.Fatalf("replacement = %+v", got)
	}
	if first.Top != f.root || first.SupersedeBranch != developTracking {
		t.Fatalf("first = %+v", first)
	}

	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	other := f.worktree(t, "other", a)
	second := f.recorded(t, IntakeRequest{Dir: other, Head: b})
	if first.EnvFiles[0].Path == second.EnvFiles[0].Path || first.EnvFiles[0].Digest != second.EnvFiles[0].Digest {
		t.Fatalf("env files = %+v and %+v", first.EnvFiles, second.EnvFiles)
	}
	f.wantReplaced(t, first.ID, second.ID)
	if got := f.record(t, second.ID); got.State != RequestPending || !got.FirstQueuedAt.Equal(first.RequestedAt) {
		t.Fatalf("successor = %+v", got)
	}
}

func TestTargetGroupKeepsUnrelatedRequests(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"required", "user", "base", "env", "joined"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f := newTargetFixture(t)
			a := f.commit(t, f.dev, "a")
			f.integrate(t, a)
			in := IntakeRequest{Head: a}
			switch mode {
			case "required", "user":
				in.QueuePurpose = mode
				in.Policy = "all"
			case "base":
				in.Base = headOf(t, f.root)
			}
			first := f.recorded(t, in)
			switch mode {
			case "required", "user":
				if got := first.Replacement(); got.Enabled || got.Reason != replacementOffProtected || got.Message == "" {
					t.Fatalf("replacement = %+v", got)
				}
			case "joined":
				if got := f.submit(t, IntakeRequest{Head: a, QueueIntent: QueueIntent{QueuePurpose: "required"}}); got.Intake != IntakeLive || got.Record.Replacement().RetainedBy != "joined_request" {
					t.Fatalf("join = %+v", got)
				}
			case "env":
				writeIntakeFile(t, filepath.Join(f.dev, ".env"), "TOKEN=two\n")
			}
			b := f.commit(t, f.dev, "b")
			f.integrate(t, b)
			second := IntakeRequest{Dir: f.dev, Head: b}
			if mode == "required" || mode == "user" {
				f.recorded(t, second)
			} else {
				wantRefusal(t, f.submit(t, second), "repository_pending_limit")
			}
			if got := f.record(t, first.ID); got.State != RequestPending {
				t.Fatalf("request was not kept: %+v", got)
			}
		})
	}
}

// Even a commit that contains another task's commit replaces nothing before
// integration.
func TestUnintegratedTaskBranchesStayApart(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	f.integrate(t, headOf(t, f.dev))
	one := f.worktree(t, "task-one", "develop")
	a := f.commit(t, one, "a")
	two := f.worktree(t, "task-two", a)
	f.commit(t, two, "b")
	first := f.recorded(t, IntakeRequest{Dir: one, CheckDirty: true})
	second := f.seedPending(t, IntakeRequest{Dir: two, CheckDirty: true})
	if first.SupersedeBranch != "refs/heads/task-one" || second.SupersedeBranch != "refs/heads/task-two" {
		t.Fatalf("groups = %q and %q", first.SupersedeBranch, second.SupersedeBranch)
	}
	if got := f.record(t, first.ID); got.State != RequestPending {
		t.Fatalf("unintegrated request was not kept: %+v", got)
	}
}

func TestTargetGroupOffReasons(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	base := headOf(t, f.dev)
	task := f.worktree(t, "task", "develop")
	a := f.commit(t, task, "a")
	check := func(want string, in IntakeRequest) {
		t.Helper()
		// Each reason describes a separate intake, independent of repository capacity.
		isolated := f
		isolated.store = newTestStore(t)
		rec := isolated.recorded(t, in)
		got := rec.Replacement()
		if got.Enabled || rec.SupersedeBranch != "" || got.Reason != want || got.Message == "" {
			t.Fatalf("replacement = %+v, want off with %s", got, want)
		}
	}
	check(replacementOffTargetMissing, IntakeRequest{Head: a})
	// A ref below the name is not the target.
	f.git(t, f.root, "update-ref", developTracking+"/below", a)
	check(replacementOffTargetMissing, IntakeRequest{Head: a, Base: base})
	f.git(t, f.root, "update-ref", "-d", developTracking+"/below")

	f.integrate(t, base)
	b := f.commit(t, task, "b")
	check(replacementOffNotInTarget, IntakeRequest{Head: b})
	check(replacementOffRerunFresh, IntakeRequest{Head: base, Fresh: true})
	// The branch rule still applies to a commit outside the target.
	if got := f.recorded(t, IntakeRequest{Dir: task, Head: b, Base: base}).Replacement(); !got.Enabled || got.Group != "branch" || got.Name != "task" {
		t.Fatalf("branch fallback = %+v", got)
	}

	plain := newIntakeFixture(t, nil)
	if got := plain.submit(t, IntakeRequest{CheckDirty: true}).Record.Replacement(); got.Reason != replacementOffPolicy {
		t.Fatalf("no policy = %+v", got)
	}
	expiry := strings.Replace(intakeConfig, "    full:\n", "    full:\n      purpose: feedback\n      queue_expire_after: 1h\n", 1)
	expiring := newIntakeFixture(t, map[string]string{"dva.yml": expiry})
	if got := expiring.submit(t, IntakeRequest{Head: headOf(t, expiring.root)}).Record.Replacement(); got.Reason != replacementOffPolicy {
		t.Fatalf("pinned with expiry alone = %+v", got)
	}
	pending := strings.Replace(intakeConfig, "    full:\n", "    full:\n      purpose: feedback\n      queue_supersede_pending: true\n", 1)
	pinned := newIntakeFixture(t, map[string]string{"dva.yml": pending})
	if got := pinned.submit(t, IntakeRequest{Head: headOf(t, pinned.root)}).Record.Replacement(); got.Reason != replacementOffPinned {
		t.Fatalf("pinned = %+v", got)
	}
}

// The same commit is submitted from its task branch and again after it is
// integrated.
func TestSameCommitMovesToTargetGroup(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"move", "joined", "claimed", "required"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			f := newTargetFixture(t)
			a := f.commit(t, f.dev, "a")
			f.integrate(t, a)
			ancestor := f.recorded(t, IntakeRequest{Head: a})
			task := f.worktree(t, "task", "develop")
			x := f.commit(t, task, "x")
			first := f.seedPending(t, IntakeRequest{Dir: task, CheckDirty: true})
			if first.SupersedeBranch != "refs/heads/task" {
				t.Fatalf("task request = %+v", first)
			}
			if got := f.record(t, ancestor.ID); got.State != RequestPending {
				t.Fatalf("a branch group replaced a target request: %+v", got)
			}
			switch mode {
			case "joined":
				if got := f.submit(t, IntakeRequest{Head: x, QueueIntent: QueueIntent{QueuePurpose: "required"}}); got.Intake != IntakeLive {
					t.Fatalf("join = %+v", got)
				}
			case "claimed":
				if _, err := f.store.markRunning(first.ID, "lease", drainNote{}, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			before := *f.record(t, first.ID).LiveJoins

			f.integrate(t, x)
			in := IntakeRequest{Head: x}
			if mode == "required" {
				in.QueuePurpose = mode
			}
			again := f.submit(t, in)
			if again.Intake != IntakeLive || again.Record.ID != first.ID || again.Detail != "" {
				t.Fatalf("repeat = %+v", again)
			}
			got := f.record(t, first.ID)
			last := got.Submissions[len(got.Submissions)-1]
			if mode != "move" {
				if got.SupersedeBranch != first.SupersedeBranch || *got.LiveJoins != before+1 || last.Outcome != "joined" {
					t.Fatalf("protected history moved: %+v", got)
				}
				if got := f.record(t, ancestor.ID); got.State != RequestPending {
					t.Fatalf("ancestor = %+v", got)
				}
				return
			}
			if got.SupersedeBranch != developTracking || *got.LiveJoins != 0 || last.Outcome != "repeated" {
				t.Fatalf("not moved: %+v", got)
			}
			f.wantReplaced(t, ancestor.ID, first.ID)
			b := f.commit(t, task, "b")
			f.integrate(t, b)
			f.wantReplaced(t, first.ID, f.recorded(t, IntakeRequest{Head: b}).ID)
		})
	}
}

func TestTargetCoalescesIntegratedBranchAfterWorktreeRemoval(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	f.integrate(t, headOf(t, f.dev))
	task := f.worktree(t, "topic", "develop")
	a := f.commit(t, task, "a")
	first := f.recorded(t, IntakeRequest{Dir: task, Head: a})
	if first.PendingTarget != developTracking || first.SupersedeBranch != "refs/heads/topic" {
		t.Fatalf("branch request = %+v", first)
	}
	f.git(t, f.dev, "merge", "--ff-only", a)
	f.git(t, f.root, "worktree", "remove", task)
	f.git(t, f.dev, "branch", "-d", "topic")
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	second := f.recorded(t, IntakeRequest{Head: b})
	f.wantReplaced(t, first.ID, second.ID)
	if got := f.record(t, second.ID); !got.FirstQueuedAt.Equal(first.RequestedAt) {
		t.Fatalf("lost original wait: %+v", got)
	}
	replay := f.submit(t, IntakeRequest{Head: a})
	if replay.Intake != IntakeFinished || replay.Record.ID != first.ID || replay.ExitCode != 1 {
		t.Fatalf("replay = %+v", replay)
	}
}

func TestPendingTargetScopeKeepsUnrelatedObligations(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	f.integrate(t, headOf(t, f.dev))
	task := f.worktree(t, "topic", "develop")
	a := f.commit(t, task, "a")
	first := f.recorded(t, IntakeRequest{Dir: task, Head: a})
	b := f.commit(t, f.dev, "unrelated")
	f.integrate(t, b)
	second := f.seedPending(t, IntakeRequest{Head: b})
	if !first.pendingTargetScope(second) || f.record(t, first.ID).State != RequestPending {
		t.Fatal("matching target alone must not replace unrelated history")
	}
	joined := uint64(1)
	for name, change := range map[string]func(*QueueRequestRecord){
		"legacy":       func(r *QueueRequestRecord) { r.PendingTarget = "" },
		"other target": func(r *QueueRequestRecord) { r.PendingTarget = "refs/remotes/origin/main" },
		"other base":   func(r *QueueRequestRecord) { r.Base = a },
		"claimed":      func(r *QueueRequestRecord) { r.FirstClaimedAt = time.Now() },
		"joined":       func(r *QueueRequestRecord) { r.LiveJoins = &joined },
		"federated":    func(r *QueueRequestRecord) { r.FederationScope = "remote" },
		"required":     func(r *QueueRequestRecord) { r.QueuePurpose = "required" },
		"user":         func(r *QueueRequestRecord) { r.QueuePurpose = "user" },
	} {
		r := first
		change(&r)
		if r.pendingTargetScope(second) {
			t.Errorf("%s: unexpectedly eligible", name)
		}
	}
}

func TestTargetGroupReplay(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	first := f.recorded(t, IntakeRequest{Head: a})
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	second := f.recorded(t, IntakeRequest{Head: b})
	f.wantReplaced(t, first.ID, second.ID)

	replay := f.submit(t, IntakeRequest{Dir: f.dev, Head: a})
	if replay.Intake != IntakeFinished || replay.Record.ID != first.ID || replay.Record.State != RequestCancelled || replay.ExitCode != 1 {
		t.Fatalf("replay = %+v", replay)
	}
	rerun := f.recorded(t, IntakeRequest{Head: a, Rerun: true})
	if rerun.ID == first.ID || rerun.Replacement().Reason != replacementOffRerunFresh {
		t.Fatalf("rerun = %+v", rerun)
	}
	if _, err := f.store.Cancel(rerun.ID, "done"); err != nil {
		t.Fatal(err)
	}
	if rec := f.recorded(t, IntakeRequest{Head: a, QueueIntent: QueueIntent{QueuePurpose: "required"}}); rec.ID == first.ID {
		t.Fatalf("required request was suppressed: %+v", rec)
	}
}

// Without a purpose the submitter never agreed to replacement, so an earlier
// cancellation is not an answer to a new request.
func TestTargetGroupRecordsRequestWithoutPurposeAgain(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	path := filepath.Join(f.dev, "dva.yml")
	spec, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	older := strings.Replace(string(spec), "queue_policy: latest-pending", "purpose: feedback\n      queue_supersede_pending: true", 1)
	writeTreeFile(t, path, older)
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	first := f.recorded(t, IntakeRequest{Dir: f.dev, CheckDirty: true})
	if first.QueuePurpose != "" || first.SupersedeBranch != developTracking {
		t.Fatalf("first = %+v", first)
	}
	f.integrate(t, f.commit(t, f.dev, "b"))
	second := f.recorded(t, IntakeRequest{Dir: f.dev, CheckDirty: true})
	f.wantReplaced(t, first.ID, second.ID)

	again := f.recorded(t, IntakeRequest{Dir: f.worktree(t, "again", a), CheckDirty: true})
	if again.ID == first.ID || again.Key != first.Key || again.State != RequestPending {
		t.Fatalf("again = %+v", again)
	}
}

func TestReplacementScopeSeparatesExecutors(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	rec := f.recorded(t, IntakeRequest{Head: a})
	if !rec.sameReplacementScope(rec) {
		t.Fatal("a request is outside its own scope")
	}
	for name, change := range map[string]func(*QueueRequestRecord){
		"executor":   func(r *QueueRequestRecord) { r.Executor = "other" },
		"federation": func(r *QueueRequestRecord) { r.FederationScope = "remote" },
	} {
		other := rec
		change(&other)
		if rec.sameReplacementScope(other) || other.sameReplacementScope(rec) {
			t.Errorf("%s: unexpectedly in scope", name)
		}
	}
}

// declareExample also declares a tracked env file, not yet committed.
func (f targetFixture) declareExample(t *testing.T) {
	t.Helper()
	path := filepath.Join(f.dev, "dva.yml")
	spec, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeTreeFile(t, path, strings.Replace(string(spec), "  - {path: .env}\n", "  - {path: .env}\n  - {path: .env.example}\n", 1))
	writeTreeFile(t, filepath.Join(f.dev, ".env.example"), "DVA_TEST_PIN=one\n")
}

// The older folder has a local .env and the newer one does not, and the tracked
// .env.example changed between the commits.
func TestKeptRequestsNameDifferingEnvFiles(t *testing.T) {
	t.Parallel()
	for _, group := range []string{"target", "branch"} {
		t.Run(group, func(t *testing.T) {
			t.Parallel()
			f := newTargetFixture(t)
			f.declareExample(t)
			a := f.commit(t, f.dev, "a")
			f.integrate(t, a)
			dir := f.dev
			if group == "branch" {
				dir = f.worktree(t, "task", a)
				a = f.commit(t, dir, "task")
			}
			first := f.recorded(t, IntakeRequest{Dir: dir, Head: a})
			if group == "branch" {
				if first.PendingTarget != developTracking {
					t.Fatalf("branch request = %+v", first)
				}
				f.git(t, f.dev, "merge", "--ff-only", a)
			}
			writeTreeFile(t, filepath.Join(f.dev, ".env.example"), "DVA_TEST_PIN=two\n")
			b := f.commit(t, f.dev, "b")
			f.integrate(t, b)
			other := f.worktree(t, "other", b)
			if err := os.Remove(filepath.Join(other, ".env")); err != nil {
				t.Fatal(err)
			}
			in := IntakeRequest{Dir: other, Head: b}
			locations := []string{".env", ".env.example"}

			refused := f.submit(t, in)
			wantRefusal(t, refused, "repository_pending_limit")
			if want := map[string][]string{first.ID: locations}; !reflect.DeepEqual(refused.EnvDifferences, want) {
				t.Fatalf("refusal names %v, want %v", refused.EnvDifferences, want)
			}

			// queue explain reads the same comparison from either record.
			second := f.seedPending(t, in)
			for _, pair := range [][2]QueueRequestRecord{{first, second}, {second, first}} {
				got, err := f.store.DifferingEnvFiles(pair[0])
				if want := map[string][]string{pair[1].ID: locations}; err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("explain names %v %v, want %v", got, err, want)
				}
			}
		})
	}
}

// An accepted submission names the same differences as a refusal. The ignored
// .env holds secrets, so only locations may leave the comparison.
func TestRecordedRequestNamesDifferingEnvFiles(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	f.declareExample(t)
	writeTreeFile(t, filepath.Join(f.dev, ".env"), "TOKEN=private-before\n")
	first := f.submit(t, requiredCandidate(f.dev, f.commit(t, f.dev, "a")))
	if first.Intake != IntakeRecorded || len(first.EnvDifferences) != 0 {
		t.Fatalf("first = %+v", first)
	}
	writeTreeFile(t, filepath.Join(f.dev, ".env"), "TOKEN=private-after\n")
	writeTreeFile(t, filepath.Join(f.dev, ".env.example"), "DVA_TEST_PIN=private-pin\n")
	second := f.submit(t, requiredCandidate(f.dev, f.commit(t, f.dev, "b")))
	want := map[string][]string{first.Record.ID: {".env", ".env.example"}}
	if second.Intake != IntakeRecorded || !reflect.DeepEqual(second.EnvDifferences, want) {
		t.Fatalf("second = %+v, want recorded naming %v", second, want)
	}
	if got := f.record(t, first.Record.ID); got.State != RequestPending {
		t.Fatalf("first after second = %+v, want pending", got)
	}
	data, err := json.Marshal(second)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-before", "private-after", "private-pin"} {
		if strings.Contains(string(data), secret) {
			t.Errorf("result exposes %q: %s", secret, data)
		}
	}
}

func TestTrackedEnvironmentIgnoresSubmittingBranch(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	f.declareExample(t)
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	reference := f.recorded(t, IntakeRequest{Dir: f.dev, Head: a})
	other := f.worktree(t, "other", a)
	writeTreeFile(t, filepath.Join(other, ".env.example"), "DVA_TEST_PIN=other\n")
	f.commit(t, other, "other")
	f.store = newTestStore(t)
	rec := f.recorded(t, IntakeRequest{Dir: other, Head: a})
	if rec.Top != other || !equalEnvStates(rec.EnvFiles, reference.EnvFiles) {
		t.Fatalf("env files = %+v, want %+v", rec.EnvFiles, reference.EnvFiles)
	}
	dc, _, skip := readDrainConfig(t.Context(), rec, drainTree(t, rec), drainTestPolicy())
	if skip != nil || !slices.Contains(dc.opts.Env, "DVA_TEST_PIN=one") {
		t.Fatalf("drain did not use the pinned commit: %v", skip)
	}
}

func TestTargetGroupReplayAfterSuccessorFinished(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	a := f.commit(t, f.dev, "a")
	f.integrate(t, a)
	first := f.recorded(t, IntakeRequest{Head: a})
	b := f.commit(t, f.dev, "b")
	f.integrate(t, b)
	second := f.recorded(t, IntakeRequest{Head: b})
	finishRequest(t, f.store, second.ID, RequestFail)
	if again := f.recorded(t, IntakeRequest{Head: a}); again.ID == first.ID {
		t.Fatalf("a finished successor suppressed the request: %+v", again)
	}
}

func TestReviewQueueComparesTargetGroupAcrossWorktrees(t *testing.T) {
	t.Parallel()
	f := newTargetFixture(t)
	older := testRecord("old")
	older.ID, older.State, older.Head = "old", RequestPending, headOf(t, f.dev)
	older.CommonDir, older.RequestedAt = filepath.Join(f.root, ".git"), time.Now()
	older.SupersedeBranch = developTracking
	older.EnvFiles = []RequestEnvFile{{Path: "/one/.env", Location: ".env", Present: true, Digest: "d"}}
	newer := older
	newer.ID, newer.Top, newer.Head, newer.RequestedAt = "new", "/other", f.commit(t, f.dev, "b"), older.RequestedAt.Add(time.Second)
	newer.EnvFiles = []RequestEnvFile{{Path: "/other/.env", Location: ".env", Present: true, Digest: "d"}}
	if got := ReviewQueue(t.Context(), []QueueRequestRecord{older, newer})["old"]; got.NewerID != "new" || got.Relation != "ancestor" {
		t.Fatalf("review = %+v", got)
	}
	for name, change := range map[string]func(*QueueRequestRecord){
		"branch": func(r *QueueRequestRecord) { r.SupersedeBranch = "refs/heads/develop" },
		"target": func(r *QueueRequestRecord) { r.SupersedeBranch = "refs/remotes/origin/main" },
		"env": func(r *QueueRequestRecord) {
			r.EnvFiles = []RequestEnvFile{{Location: ".env", Present: true, Digest: "e"}}
		},
	} {
		r := newer
		change(&r)
		if got := ReviewQueue(t.Context(), []QueueRequestRecord{older, r})["old"]; got.NewerID != "" {
			t.Fatalf("%s: compared %+v", name, got)
		}
	}
}

func TestEqualEnvStates(t *testing.T) {
	base := []RequestEnvFile{{Path: "/a/x", Location: "x", Present: true, Digest: "1"}, {Path: "/a/y", Location: "y"}}
	moved := []RequestEnvFile{{Path: "/b/x", Location: "x", Present: true, Digest: "1"}, {Path: "/b/y", Location: "y"}}
	if !equalEnvStates(base, moved) || !equalEnvStates(nil, []RequestEnvFile{}) {
		t.Fatal("equal inputs differ")
	}
	for _, other := range [][]RequestEnvFile{
		{moved[1], moved[0]}, moved[:1], nil,
		{{Location: "x", Present: true, Digest: "2"}, moved[1]},
		{{Location: "z", Present: true, Digest: "1"}, moved[1]},
		{moved[0], {Location: "y", Present: true}},
	} {
		if equalEnvStates(base, other) {
			t.Fatalf("different inputs are equal: %+v", other)
		}
	}
}

func TestIdleEligibilityOfTargetGroup(t *testing.T) {
	now, joins := kst(t, "12:00"), uint64(0)
	r := QueueRequestRecord{State: RequestPending, QueueIntent: QueueIntent{QueuePurpose: "optional"}, QueuePolicy: "latest-pending",
		SupersedeBranch: developTracking, UID: os.Getuid(), LiveJoins: &joins, RequestedAt: now.Add(-time.Hour),
		Estimate: RequestEstimate{Class: "heavy", Timeout: "1m", WaitTimeout: "1m"}}
	if !idleEligible(r, now) {
		t.Fatal("pinned target commit rejected")
	}
	r.SupersedeBranch, r.ReplacementOff = "", replacementOffNotInTarget
	if idleEligible(r, now) {
		t.Fatal("pinned commit outside the target accepted")
	}
}

func TestReplacementOfOlderRecords(t *testing.T) {
	for data, want := range map[string]QueueReplacement{
		`{"state":"pending"}`: {Reason: replacementOffUnknown, Message: replacementOffMessages[replacementOffUnknown]},
		`{"state":"pending","replacement_off_reason":"from_a_newer_version"}`: {Reason: replacementOffUnknown, Message: replacementOffMessages[replacementOffUnknown]},
		`{"state":"pending","supersede_branch":"refs/heads/develop"}`:         {Enabled: true, Group: "branch", Name: "develop", RetainedBy: "join_history_unknown"},
	} {
		var rec QueueRequestRecord
		if err := json.Unmarshal([]byte(data), &rec); err != nil {
			t.Fatal(err)
		}
		if got := rec.Replacement(); got != want {
			t.Fatalf("%s = %+v, want %+v", data, got, want)
		}
	}
	data, err := json.Marshal(QueueRequestRecord{})
	if err != nil || strings.Contains(string(data), "replacement_off_reason") {
		t.Fatalf("empty reason is written: %s, %v", data, err)
	}
}
