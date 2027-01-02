package cirun

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestStepReuseUsesDeclaredInputAndFreshBypasses(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := runGit(root, "init"); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "input"), []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("count\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root)
	state := t.TempDir()
	step := config.CIStep{Name: "cached", Run: "printf x >> count", Reuse: &config.CIReuse{Inputs: []string{"input"}, Tools: []string{"sh"}, Outputs: []string{"count"}, MaxAge: "1h"}}
	r, err := Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(step)})
	if err != nil || r.Steps[0].Reuse == nil || r.Steps[0].Reuse.Disposition != "executed" {
		t.Fatalf("first run report=%+v err=%v", r.Steps, err)
	}
	if got := r.Steps[0].Reuse.Reason; got != "miss" {
		t.Fatalf("cache miss not recorded: %q", got)
	}
	engine, err := reuseEngineHash()
	if err != nil || engine == "" || r.Steps[0].Reuse.EngineSHA256 != engine {
		t.Fatalf("missing engine identity on miss: %v", err)
	}
	original := r.Steps[0].Duration
	r, err = Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(step)})
	if err != nil || r.Steps[0].Reuse == nil || r.Steps[0].Reuse.Disposition != "reused" {
		t.Fatalf("second run report=%+v err=%v", r.Steps, err)
	}
	if r.Steps[0].Reuse.EngineSHA256 != engine {
		t.Fatal("missing engine identity on hit")
	}
	if original <= 0 || r.Steps[0].Reuse.OriginalDuration != original {
		t.Fatalf("original duration: got %s, want %s", r.Steps[0].Reuse.OriginalDuration, original)
	}
	count, err := os.ReadFile(filepath.Join(root, "count"))
	if err != nil || string(count) != "x" {
		t.Fatalf("cache did not avoid command: %q err=%v", count, err)
	}
	r, err = Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Fresh: true, Profile: profile(step)})
	if err != nil || r.Steps[0].Reuse == nil || r.Steps[0].Reuse.Disposition != "bypassed" {
		t.Fatalf("fresh report=%+v err=%v", r.Steps, err)
	}
	count, _ = os.ReadFile(filepath.Join(root, "count"))
	if string(count) != "xx" {
		t.Fatalf("fresh failed to execute: %q", count)
	}
}

func TestStepReuseSeparatesSelectedTargets(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := runGit(root, "init"); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "input"), []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root)
	step := config.CIStep{Name: "docs", Run: "true", Reuse: &config.CIReuse{Inputs: []string{"input"}, Environment: []string{"DVA_CI_TARGET"}, MaxAge: "1h"}}
	first, err := reuseFor(context.Background(), root, step, []string{"DVA_CI_TARGET=docs/a.md"})
	if err != nil {
		t.Fatal(err)
	}
	same, err := reuseFor(context.Background(), root, step, []string{"DVA_CI_TARGET=docs/a.md"})
	if err != nil || first.key != same.key {
		t.Fatalf("same target did not produce same key: %v", err)
	}
	staged, err := reuseFor(t.Context(), root, step, []string{"DVA_CI_TARGET=docs/a.md", config.CIStagedHeadEnv + "=snapshot-a"})
	if err != nil || first.key == staged.key {
		t.Fatalf("ordinary and staged executions shared a key: %v", err)
	}
	changed, err := reuseFor(t.Context(), root, step, []string{"DVA_CI_TARGET=docs/a.md", config.CIStagedHeadEnv + "=snapshot-b"})
	if err != nil || staged.key == changed.key {
		t.Fatalf("different snapshots shared a key: %v", err)
	}
	other, err := reuseFor(context.Background(), root, step, []string{"DVA_CI_TARGET=docs/b.md"})
	if err != nil || first.key == other.key {
		t.Fatalf("different targets shared a key: %v", err)
	}
}

func TestStepReuseRejectsChangedInputsAndMissingOutputs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := runGit(root, "init"); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "input"), []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("count\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root)
	state := t.TempDir()
	step := config.CIStep{Name: "cached", Run: "printf x >> count", Reuse: &config.CIReuse{Inputs: []string{"input"}, Tools: []string{"sh"}, Outputs: []string{"count"}, MaxAge: "1h"}}
	for _, mutation := range []func() error{
		func() error { return os.WriteFile(filepath.Join(root, "input"), []byte("two"), 0o600) },
		func() error { return os.Remove(filepath.Join(root, "count")) },
	} {
		if _, err := Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(step)}); err != nil {
			t.Fatal(err)
		}
		if err := mutation(); err != nil {
			t.Fatal(err)
		}
		r, err := Run(context.Background(), Options{Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Env: os.Environ(), Profile: profile(step)})
		if err != nil || r.Steps[0].Reuse == nil || r.Steps[0].Reuse.Disposition != "executed" {
			t.Fatalf("mutation report=%+v err=%v", r.Steps, err)
		}
	}
	_, err := reuseInputs(context.Background(), root, []string{"../outside"}, false)
	if err == nil || !strings.Contains(err.Error(), "escapes root") {
		t.Fatalf("escape err=%v", err)
	}
}

func TestReuseToolHashesMiseSelectedExecutable(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(dir, "first")
	second := filepath.Join(dir, "second")
	for path, body := range map[string]string{first: "#!/bin/sh\necho first\n", second: "#!/bin/sh\necho second\n"} {
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mise := filepath.Join(bin, "mise")
	if err := os.WriteFile(mise, []byte("#!/bin/sh\nprintf '%s\\n' \"$DVA_REUSE_SELECTED\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("mise", filepath.Join(bin, "go")); err != nil {
		t.Fatal(err)
	}
	base := "PATH=" + bin
	// macOS temporary paths may be exposed through /var while EvalSymlinks
	// reports /private/var, as production reuseTool does.
	first, _ = filepath.EvalSymlinks(first)
	second, _ = filepath.EvalSymlinks(second)
	one, err := reuseTool(context.Background(), dir, "go", []string{base, "DVA_REUSE_SELECTED=" + first})
	if err != nil {
		t.Fatal(err)
	}
	two, err := reuseTool(context.Background(), dir, "go", []string{base, "DVA_REUSE_SELECTED=" + second})
	if err != nil {
		t.Fatal(err)
	}
	if one == two || !strings.HasPrefix(one, first+"\x00") || !strings.HasPrefix(two, second+"\x00") {
		t.Fatalf("mise selection was not fingerprinted: %q %q", one, two)
	}
}

// A reuse probe is DVA's bookkeeping, so the run's deadline bounds it, not the step timeout
// (ISSUE-628). The profile timeout and the caller deadline reach the probe through the same
// parent context; the test fires a caller deadline once the probe is running, so a loaded host
// cannot make the deadline fire before the probe starts. A probe that hangs past it times the
// step out and its dependents are skipped.
func TestReuseProbeBoundedByRunDeadline(t *testing.T) {
	root, step := reuseFixture(t)
	state := t.TempDir()
	running := filepath.Join(t.TempDir(), "probe-running")
	step.Reuse.Probes = []string{"touch " + running + "; sleep 30"}
	dependent := config.CIStep{Name: "dependent", Run: "touch should-not-run", DependsOn: []string{step.Name}}
	p := profile(step, dependent)
	p.Timeout = "2m"
	no := false
	p.FailFast = &no
	p.MaxParallel = 1
	ctx := newTriggeredDeadline()
	type result struct {
		r   Report
		err error
	}
	done := make(chan result, 1)
	go func() {
		r, err := Run(ctx, Options{Root: root, ProfileName: "full", Profile: p, StateDir: state, lockDirectory: state, Env: os.Environ()})
		done <- result{r, err}
	}()
	waitUntil(t, "the reuse probe starting", func() bool {
		_, err := os.Stat(running)
		return err == nil
	})
	fired := time.Now()
	ctx.expire()
	var got result
	select {
	case got = <-done:
	case <-time.After(slotHangGuard):
		t.Fatal("the run deadline did not stop the probe")
	}
	r, err := got.r, got.err
	if err == nil || len(r.Steps) != 2 || r.Steps[0].Status != "timed_out" || r.Steps[1].Status != "skipped" {
		t.Fatalf("probe timeout report=%+v err=%v", r.Steps, err)
	}
	// The probe's own cap also reports timed_out, so only the elapsed time shows that the run
	// deadline stopped it: the cap cannot fire until reuseCommandTimeout after the probe started,
	// which was before the deadline fired.
	if elapsed := time.Since(fired); elapsed >= reuseCommandTimeout {
		t.Fatalf("the run deadline did not stop the probe, its own cap did: %s", elapsed)
	}
	if _, err := os.Stat(filepath.Join(root, "should-not-run")); !os.IsNotExist(err) {
		t.Fatalf("dependent ran after probe timeout: %v", err)
	}
}

// Post-execution verification stopped by cancellation or the profile deadline is reported as
// such, not as a reuse integrity failure: the inputs did not change, the check was cut short.
// The probe signals when it runs for verification, and the test cancels then.
func TestReuseVerificationInterruptedIsNotIntegrityFailure(t *testing.T) {
	root, step := reuseFixture(t)
	state, marks := t.TempDir(), t.TempDir()
	ran, verifying := filepath.Join(marks, "ran"), filepath.Join(marks, "verifying")
	step.Run = "touch " + ran
	step.Reuse.Outputs = nil
	step.Reuse.Probes = []string{"if [ -e " + ran + " ]; then touch " + verifying + "; sleep 30; fi; echo v1"}
	p := profile(step)
	p.Timeout = "2m"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Cancel as soon as verification starts, however late that is; the 2m profile bounds the run.
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(verifying); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	r, err := Run(ctx, Options{Root: root, ProfileName: "full", Profile: p, StateDir: state, lockDirectory: state, Env: os.Environ()})
	if err == nil || len(r.Steps) != 1 {
		t.Fatalf("report=%+v err=%v", r.Steps, err)
	}
	if got := r.Steps[0]; got.Status != "canceled" || strings.Contains(got.Error, "changed declared reuse inputs") {
		t.Fatalf("interrupted verification reported as %s: %s", got.Status, got.Error)
	}
	if _, err := os.Stat(verifying); err != nil {
		t.Fatalf("verification probe never ran: %v", err)
	}
}

// A reuse input command run through CommandContext (git, for example) and killed by the profile
// or caller deadline, or by cancellation, returns only its *ExitError ("signal: killed"),
// without wrapping the context error. The step must still report timed_out or canceled from the
// parent context, not failed.
func TestReusePreparationFailureUsesParentContext(t *testing.T) {
	killed := errors.New("signal: killed")
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	canceled, stop := context.WithCancel(context.Background())
	stop()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"deadline", expired, "timed_out"},
		{"canceled", canceled, "canceled"},
		{"live", context.Background(), "failed"},
	} {
		r, err := reusePreparationFailure(tc.ctx, StepReport{Name: "unit", StartedAt: time.Now()}, killed)
		if r.Status != tc.want || !errors.Is(err, killed) || r.Error != killed.Error() {
			t.Errorf("%s: status=%q error=%q err=%v, want %s", tc.name, r.Status, r.Error, err, tc.want)
		}
	}
}

// A failed post-execution verification is an integrity failure only when the inputs can no
// longer be shown unchanged. A deadline or cancellation that cut it short, whether the parent
// context's or a probe's or mise's own 10s cap while the parent is still live, is a timeout or
// cancellation (ISSUE-628).
func TestReuseVerifyFailureClassification(t *testing.T) {
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	canceled, stop := context.WithCancel(context.Background())
	stop()
	capped := fmt.Errorf("reuse probe failed: %w", context.DeadlineExceeded)
	stopped := fmt.Errorf("mise which sh: %w", context.Canceled)
	killed := errors.New("signal: killed")
	changed := errors.New("reuse fingerprint probe failed: exit_code=1 (output withheld)")
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		err       error
		want      string
		integrity bool
	}{
		{"probe cap, parent live", context.Background(), capped, "timed_out", false},
		{"inner cancel, parent live", context.Background(), stopped, "canceled", false},
		{"parent deadline", expired, killed, "timed_out", false},
		{"parent canceled", canceled, killed, "canceled", false},
		{"probe failed, parent live", context.Background(), changed, "failed", true},
	} {
		r, err := reuseVerifyFailure(tc.ctx, StepReport{Name: "unit", StartedAt: time.Now()}, tc.err)
		_, integrity := errors.AsType[*reuseIntegrityError](err)
		if r.Status != tc.want || integrity != tc.integrity || !errors.Is(err, tc.err) {
			t.Errorf("%s: status=%q integrity=%v err=%v, want %s integrity=%v", tc.name, r.Status, integrity, err, tc.want, tc.integrity)
		}
	}
}

// os/exec's Wait prefers the kill's *ExitError over the context error, so a mise which killed by
// its deadline must still report the deadline. Otherwise post-execution verification would call
// a capped run an integrity failure.
func TestMiseWhichErrorReportsDeadline(t *testing.T) {
	killed := &exec.ExitError{}
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	canceled, stop := context.WithCancel(context.Background())
	stop()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		want error
	}{
		{"deadline", expired, context.DeadlineExceeded},
		{"canceled", canceled, context.Canceled},
	} {
		if err := miseWhichError(tc.ctx, "sh", killed); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
	failed := errors.New("exit status 1")
	if err := miseWhichError(context.Background(), "sh", failed); !errors.Is(err, failed) || !strings.Contains(err.Error(), "mise which sh") {
		t.Errorf("live context: got %v", err)
	}
}

// A mise which that hangs past its caller's deadline returns the deadline, whichever of the
// process exit and the deadline the select sees first.
func TestRunMiseWhichHonorsParentDeadline(t *testing.T) {
	dir := t.TempDir()
	mise := filepath.Join(dir, "mise")
	if err := os.WriteFile(mise, []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := runMiseWhich(ctx, dir, mise, "sh", os.Environ()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v, want the deadline", err)
	}
	if elapsed := time.Since(started); elapsed >= reuseCommandTimeout {
		t.Fatalf("the parent deadline did not stop mise which, its own cap did: %s", elapsed)
	}
}

func TestReuseIgnoredInputsAcrossWorktrees(t *testing.T) {
	t.Parallel()
	root, other, step, opts := repositoryFixture(t)
	step.Reuse.Outputs = nil
	key := func(dir string) string {
		t.Helper()
		plan, err := reuseFor(t.Context(), dir, step, opts.Env)
		if err != nil {
			t.Fatal(err)
		}
		return plan.key
	}
	baseline := key(root)
	file := filepath.Join(other, "source", "artifact") // ignored by the fixture
	writeTestFile(t, file, "one")
	if key(other) != baseline {
		t.Fatal("default key included ignored input")
	}
	step.Reuse.IncludeIgnored = true
	empty := key(root)
	one := key(other)
	if empty == baseline || one == empty {
		t.Fatal("ignored input or opt-in missing from key")
	}
	writeTestFile(t, filepath.Join(root, "source", "artifact"), "one")
	if key(root) != one {
		t.Fatal("same ignored input should share a key")
	}
	writeTestFile(t, file, "two")
	if key(other) == one {
		t.Fatal("ignored input mutation did not invalidate key")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if key(other) != empty {
		t.Fatal("deleting ignored input should restore original key")
	}
}

func TestReuseLocationRechecksWorktreeBinding(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := runGit(root, "init"); err != nil {
		t.Skip(err)
	}
	outer := root
	root = filepath.Join(outer, "inner")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := runGit(root, "init"); err != nil {
		t.Fatal(err)
	}
	var loc reuseLocation
	common, err := loc.resolve(t.Context(), root)
	if err != nil || loc.head == "" || common != filepath.Join(root, ".git") {
		t.Fatalf("ordinary checkout: %s %v", common, err)
	}
	linked := t.TempDir()
	dir := filepath.Join(common, "worktrees", "example")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "commondir")
	for path, value := range map[string]string{filepath.Join(linked, ".git"): "gitdir: " + dir + "\n", filepath.Join(dir, "HEAD"): "ref: refs/heads/example\n", marker: "../..\n"} {
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if reuseHead(linked, common) == "" {
		t.Fatal("linked checkout missed")
	}
	if err := os.WriteFile(marker, []byte("../xx\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if reuseHead(linked, common) != "" {
		t.Fatal("accepted changed commondir")
	}
	if err := os.WriteFile(filepath.Join(common, "HEAD"), []byte("invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got, err := loc.resolve(t.Context(), root); err != nil || got != filepath.Join(outer, ".git") {
		t.Fatalf("damaged nested HEAD: %q %v", got, err)
	}
	if err := os.Rename(common, common+".moved"); err != nil {
		t.Fatal(err)
	}
	if got, err := loc.resolve(t.Context(), root); err == nil && got == common {
		t.Fatal("reused removed repository")
	}
}
