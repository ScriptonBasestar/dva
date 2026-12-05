package cirun

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// slotHangGuard bounds waits in the host slot and step timeout scope tests. It
// is only a hang guard, never a speed budget (ISSUE-627, ISSUE-628): what the
// tests check is where the step timer starts, read from the armed deadline, so
// a loaded host makes them slower, not wrong.
const slotHangGuard = 30 * time.Second

// scopeStepTimeout is the declared step timeout in tests that read the armed
// deadline. The profile timeout is longer, so the armed deadline is the step's
// own and not the profile's.
const scopeStepTimeout = 30 * time.Second

// stepDeadlineProbe records the deadline each step command runs under.
type stepDeadlineProbe struct {
	mu  sync.Mutex
	got map[string]time.Time
}

func withStepDeadlineProbe(ctx context.Context) (context.Context, *stepDeadlineProbe) {
	p := &stepDeadlineProbe{got: map[string]time.Time{}}
	return context.WithValue(ctx, stepDeadlineProbeKey{}, func(step string, deadline time.Time) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.got[step] = deadline
	}), p
}

// armedAfter checks that the step timer, declared as scopeStepTimeout, started
// no earlier than released (the slot release, or the end of other DVA work
// before the command): a timer armed at released or later ends at
// released+scopeStepTimeout or later, while a timer armed earlier ends before it.
func (p *stepDeadlineProbe) armedAfter(t *testing.T, step string, released time.Time) {
	t.Helper()
	p.mu.Lock()
	deadline, ok := p.got[step]
	p.mu.Unlock()
	if !ok {
		t.Fatalf("step %s command never ran under an armed timeout", step)
	}
	if want := released.Add(scopeStepTimeout); deadline.Before(want) {
		t.Fatalf("step %s timer started %s too early: deadline=%s want>=%s",
			step, want.Sub(deadline), deadline.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
	}
}

// syncBuffer is an output sink a test may read while Run writes to it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// waitUntil polls cond until it holds, failing at the hang guard.
// slotProfile is profile with room for setup and slot waits on a loaded host. In the host
// slot tests only step timeouts and caller deadlines the test fires are meant to stop a step,
// never profile's short default.
func slotProfile(steps ...config.CIStep) config.CIProfile {
	p := profile(steps...)
	p.Timeout = "2m"
	return p
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(slotHangGuard)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within the %s hang guard", what, slotHangGuard)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func reuseScopeRoot(t *testing.T) string {
	t.Helper()
	t.Setenv(config.CIParentRunEnv, "")
	root := t.TempDir()
	if err := runGit(root, "init"); err != nil {
		t.Skipf("git unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "input"), []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	commitAll(t, root)
	return root
}

// Reuse bookkeeping is DVA's work, not the step command's: the step timer starts
// only after key planning, whose probe takes at least 2.5s. The armed deadline is
// read through the probe, so a loaded host only pushes it later; a timer armed
// around the bookkeeping would end before started+2.5s+timeout.
func TestReuseBookkeepingNotChargedToStepTimeout(t *testing.T) {
	root, state := reuseScopeRoot(t), t.TempDir()
	output := &syncBuffer{}
	ctx, probe := withStepDeadlineProbe(context.Background())
	started := time.Now()
	report, err := Run(ctx, Options{
		Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Output: output,
		Env: os.Environ(),
		Profile: config.CIProfile{Timeout: "2m", MaxParallel: 1, Steps: []config.CIStep{
			{Name: "cached", Run: "true", Timeout: scopeStepTimeout.String(),
				Reuse: &config.CIReuse{Inputs: []string{"input"}, Tools: []string{"sh"}, MaxAge: "1h",
					Probes: []string{"sleep 2.5; echo v1"}}},
		}},
	})
	if err != nil || report.Status != "succeeded" {
		t.Fatalf("bookkeeping consumed the step timeout: status=%s err=%v log=%q", report.Status, err, output.String())
	}
	step := report.Steps[0]
	if step.Status != "succeeded" || step.Reuse == nil || step.Reuse.Disposition != "executed" {
		t.Fatalf("step=%+v reuse=%+v", step, step.Reuse)
	}
	probe.armedAfter(t, "cached", started.Add(2500*time.Millisecond))
}

// The step timeout still bounds the step command on the reuse path.
func TestReuseStepCommandStillTimesOut(t *testing.T) {
	root, state := reuseScopeRoot(t), t.TempDir()
	output := &syncBuffer{}
	report, err := Run(context.Background(), Options{
		Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Output: output,
		Env: os.Environ(),
		Profile: config.CIProfile{Timeout: "2m", MaxParallel: 1, Steps: []config.CIStep{
			{Name: "slow", Run: "sleep 30", Timeout: "1s",
				Reuse: &config.CIReuse{Inputs: []string{"input"}, Tools: []string{"sh"}, MaxAge: "1h"}},
		}},
	})
	if err == nil || report.Status == "succeeded" {
		t.Fatalf("overrunning step command was not stopped: status=%s err=%v", report.Status, err)
	}
	if step := report.Steps[0]; step.Status != "timed_out" || step.Duration >= slotHangGuard {
		t.Fatalf("step=%+v, want timed_out by the 1s step timeout", step)
	}
	if strings.Contains(output.String(), "reuse=REUSED") {
		t.Fatalf("timed out step was reused: %q", output.String())
	}
}

// Post-execution reuse verification is bookkeeping too: a verification probe slower than the
// step timeout must not time out a step whose command finished in time. The probe is fast while
// planning and sleeps only when it runs again to verify; its output is the same both times, so
// the inputs verify unchanged. A verification charged to the step timeout would end before the
// probe finishes. Two margins share the probe's own reuseCommandTimeout cap: the step command
// `true` gets reuseCommandTimeout/2-1s and the verification probe sleeps reuseCommandTimeout/2,
// leaving it as much again for shell startup before its cap.
func TestReuseVerificationNotChargedToStepTimeout(t *testing.T) {
	root, state := reuseScopeRoot(t), t.TempDir()
	seen := filepath.Join(t.TempDir(), "planned")
	output := &syncBuffer{}
	report, err := Run(context.Background(), Options{
		Root: root, ProfileName: "full", StateDir: state, lockDirectory: state, Output: output,
		Env: os.Environ(),
		Profile: config.CIProfile{Timeout: "2m", MaxParallel: 1, Steps: []config.CIStep{
			{Name: "cached", Run: "true", Timeout: (reuseCommandTimeout/2 - time.Second).String(),
				Reuse: &config.CIReuse{Inputs: []string{"input"}, Tools: []string{"sh"}, MaxAge: "1h",
					Probes: []string{fmt.Sprintf("if [ -e %s ]; then sleep %d; else touch %s; fi; echo v1",
						seen, int((reuseCommandTimeout / 2).Seconds()), seen)}}},
		}},
	})
	if err != nil || report.Status != "succeeded" {
		t.Fatalf("verification consumed the step timeout: status=%s err=%v log=%q", report.Status, err, output.String())
	}
	if step := report.Steps[0]; step.Status != "succeeded" || step.Reuse == nil || step.Reuse.Disposition != "executed" {
		t.Fatalf("step=%+v reuse=%+v", step, step.Reuse)
	}
}
