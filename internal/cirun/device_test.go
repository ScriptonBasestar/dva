//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func TestDrainLightMemoryWarning(t *testing.T) {
	for _, tc := range []struct {
		name     string
		initial  string
		final    string
		critical bool
	}{
		{"idle only", memoryWarning, memoryWarning, false},
		{"warning after admission", "", memoryWarning, false},
		{"escalation", memoryWarning, "critical memory pressure", true},
		{"disk pressure", memoryWarning, "low disk", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := strings.Replace(intakeConfig, "class: heavy", "class: light", 1)
			spec = strings.Replace(spec, `run: "true"`, `run: 'test "$DVA_RESOURCE_WORKER_LIMIT" = 1'`, 1)
			d := newDrainFixtureWith(t, map[string]string{config.FileName: spec})
			pressureProbe = func(context.Context) (string, bool) { return tc.initial, false }
			acquire := drainAcquire
			drainAcquire = func(ctx context.Context, dir string, p resourceadmission.Policy, digest, class, priority string, share resourceadmission.Share) (*resourceadmission.Lease, error) {
				if share.RequireIdle != (tc.initial == memoryWarning) {
					t.Fatalf("unexpected acquisition constraints: %+v", share)
				}
				pressureProbe = func(context.Context) (string, bool) { return tc.final, tc.critical }
				return acquire(ctx, dir, p, digest, class, priority, share)
			}
			doc := d.drain(t, t.Context())
			rec := d.record(t)
			if tc.initial == memoryWarning && tc.final == memoryWarning {
				if rec.State != RequestPass || rec.Attempts != 1 || doc.Processed.Ran != 1 {
					t.Fatalf("limited light run: %+v %+v", doc, rec)
				}
			} else if doc.State != DrainLoadHigh || rec.State != RequestPending || rec.Attempts != 0 || rec.LeaseClaim != "" || doc.Processed.Ran != 0 {
				t.Fatalf("pre-launch hold: %+v %+v", doc, rec)
			}
		})
	}
}

func TestDirectDevExternalAdmissionDeadline(t *testing.T) {
	for _, phase := range []string{"pressure", "slot"} {
		t.Run(phase, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			pressureProbe = func(context.Context) (string, bool) { return "low disk", false }
			if phase == "slot" {
				pressureProbe = func(context.Context) (string, bool) { return "", false }
				p, digest, err := resourceadmission.ReadPolicy(f.policy)
				if err != nil {
					t.Fatal(err)
				}
				holder, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				lease, err := resourceadmission.Acquire(holder, f.resource, p, digest, "heavy", "interactive")
				if err != nil {
					t.Fatal(err)
				}
				defer func() {
					if err := lease.Complete(holder); err != nil {
						t.Error(err)
					}
				}()
			}
			opts := f.options("true")
			opts.ProfileName = "dev"
			key := f.request(f.root, time.Second).Key
			t.Setenv("DVA_DEADLINE", time.Now().Add(time.Second).Format(time.RFC3339Nano))
			r, err := RunDirect(t.Context(), opts, key)
			var signal strings.Builder
			ReportCheckFailure(&signal, r, err)
			if !errors.Is(err, context.DeadlineExceeded) || r.Status != "timed_out" || f.executions(t) != 0 ||
				signal.String() != "dev-admission-deadline-v1\n" {
				t.Fatalf("signal %q, admission %+v, error %v", signal.String(), r.Admission, err)
			}
			signal.Reset()
			ReportCheckFailure(&signal, r, errors.Join(err, errors.New("cleanup")))
			r.Steps = []StepReport{{Status: "timed_out"}}
			ReportCheckFailure(&signal, r, err)
			if signal.Len() != 0 {
				t.Fatalf("ambiguous or started run signaled %q", signal.String())
			}
		})
	}
}

func TestMemoryWarningAdmitsOnlyOneLightWorker(t *testing.T) {
	t.Run("same policy", func(t *testing.T) { checkMemoryWarning(t, false) })
	t.Run("different worker limits", func(t *testing.T) { checkMemoryWarning(t, true) })
}

func TestInteractiveLightWarningWithBackgroundQueue(t *testing.T) {
	const suffix = ".selection.0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name, profile, priority, purpose string
		entrypoint, scope                string
		want                             bool
	}{
		{name: "selected dev", profile: "dev" + suffix, entrypoint: "dev", scope: "partial", priority: "interactive", want: true},
		{name: "selected commit", profile: "commit" + suffix, entrypoint: "commit", scope: "partial", priority: "interactive", want: true},
		{name: "named like a selection", profile: "dev" + suffix, entrypoint: "dev" + suffix, scope: "full", priority: "interactive"},
		{name: "wrong entrypoint", profile: "commit" + suffix, entrypoint: "dev", scope: "partial", priority: "interactive"},
		{name: "dev", profile: "dev", priority: "interactive", want: true},
		{name: "commit", profile: "commit", priority: "interactive", want: true},
		{name: "other profile", profile: "full", priority: "interactive"},
		{name: "release purpose", profile: "dev", priority: "interactive", purpose: "release"},
		{name: "normal priority", profile: "commit", priority: "normal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			p, digest, err := resourceadmission.ReadPolicy(f.policy)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			lease, err := resourceadmission.AcquireShare(ctx, f.resource, p, digest, "light", "background", resourceadmission.Share{Pool: resourceadmission.QueuePool, Cores: 1})
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := lease.Complete(ctx); err != nil {
					t.Error(err)
				}
			}()
			pressureProbe = func(context.Context) (string, bool) { return memoryWarning, false }
			opts := f.options(`test "$DVA_RESOURCE_WORKER_LIMIT" = 1`)
			opts.ProfileName, opts.Profile.Purpose = tc.profile, tc.purpose
			opts.Entrypoint, opts.Scope = tc.entrypoint, tc.scope
			opts.Profile.Admission.Class, opts.Profile.Admission.Priority = "light", tc.priority
			opts.Profile.Admission.WaitTimeout = "200ms"
			opts.Profile.Timeout = "11s" // 10s would take the short lane instead
			r, err := RunDirect(ctx, opts, f.request(f.root, time.Second).Key)
			if tc.want {
				if err != nil || r.Status != "succeeded" || f.executions(t) != 1 {
					t.Fatalf("direct light run: %+v %v", r, err)
				}
			} else if !errors.Is(err, context.DeadlineExceeded) || f.executions(t) != 0 {
				t.Fatalf("unexpected direct admission: %+v %v", r, err)
			}
		})
	}
}

func checkMemoryWarning(t *testing.T, changeWorkers bool) {
	t.Helper()
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	data := `{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m","worker_limits":{"heavy":4,"light":2}}`
	if err := os.WriteFile(f.policy, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	p, digest, err := resourceadmission.ReadPolicy(f.policy)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	lease, err := resourceadmission.Acquire(ctx, f.resource, p, digest, "light", "interactive")
	if err != nil {
		t.Fatal(err)
	}
	if changeWorkers {
		// Existing leases may have different per-process limits. This is
		// compatible and must wait for capacity, not fail policy validation.
		next := strings.Replace(data, `"heavy":4`, `"heavy":3`, 1)
		if err := os.WriteFile(f.policy, []byte(next), 0600); err != nil {
			t.Fatal(err)
		}
	}
	pressureProbe = func(context.Context) (string, bool) { return memoryWarning, false }
	opts := f.options(`test "$DVA_RESOURCE_WORKER_LIMIT" = 1`)
	opts.ProfileName = "dev"
	opts.Profile.Admission.Class = "light"
	opts.Profile.Admission.WaitTimeout = "200ms"
	source := f.request(f.root, time.Second).Key
	waiting, blocked := RunDirect(ctx, opts, source)
	if err := lease.Complete(ctx); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(blocked, context.DeadlineExceeded) || f.executions(t) != 0 {
		t.Fatalf("second light request must wait: %v", blocked)
	}
	var signal strings.Builder
	ReportCheckFailure(&signal, waiting, blocked)
	if signal.String() != "dev-admission-timeout-v1\n" {
		t.Fatalf("resource wait signal %q", signal.String())
	}
	opts.Profile.Admission.WaitTimeout = "3s"
	r, err := RunDirect(ctx, opts, source)
	if err != nil || r.Status != "succeeded" || f.executions(t) != 1 {
		t.Fatalf("idle light request: %+v %v", r, err)
	}
}

// A light request admitted on a warning must not start if the pressure
// escalates during acquisition. Its lease must be available after recovery.
func TestLightAdmissionRechecksPressureBeforeLaunch(t *testing.T) {
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	opts := f.options("true")
	opts.ProfileName = "dev"
	opts.Profile.Admission.Class = "light"
	source := f.request(f.root, time.Second).Key
	samples := 0
	pressureProbe = func(context.Context) (string, bool) {
		samples++
		if samples == 1 {
			return memoryWarning, false
		}
		return "critical memory pressure", true
	}
	_, err := RunDirect(t.Context(), opts, source)
	if err == nil || !strings.Contains(err.Error(), "critical memory pressure") || f.executions(t) != 0 {
		t.Fatalf("pressure escalation did not prevent launch: %v", err)
	}
	_, digest, err := resourceadmission.ReadPolicy(f.policy)
	if err != nil {
		t.Fatal(err)
	}
	claims, err := resourceadmission.Status(t.Context(), f.resource, digest)
	if err != nil || len(claims) != 0 {
		t.Fatalf("claim left after refusal: %v %v", claims, err)
	}
	pressureProbe = func(context.Context) (string, bool) { return "", false }
	r, err := RunDirect(t.Context(), opts, source)
	if err != nil || r.Status != "succeeded" || f.executions(t) != 1 {
		t.Fatalf("recovered run: %+v %v", r, err)
	}
}

func TestLightAdmissionHoldsWhenDiskWarningCoincides(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	opts.deviceManaged = true
	opts.Profile.Admission.Class = "light"
	pressureProbe = func(context.Context) (string, bool) {
		return classifyDevicePressure(devicePressureSample{memoryLevel: 1, diskFree: 3 << 30})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	limited, err := waitDevice(ctx, opts)
	if limited || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("low disk must hold even a light request: %v", err)
	}
}

func TestWarningStillHoldsHeavyAndScheduled(t *testing.T) {
	f := newQueueFixture(t)
	pressureProbe = func(context.Context) (string, bool) { return memoryWarning, false }
	for _, direct := range []bool{true, false} {
		opts := f.options("true")
		opts.deviceManaged = direct
		if !direct {
			opts.Profile.Admission.Class = "light"
			opts.QueueShare = true
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		limited, err := waitDevice(ctx, opts)
		cancel()
		if limited || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("direct=%v: %v", direct, err)
		}
	}
}

func TestDirectDeviceSharedRequests(t *testing.T) {
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	opts := f.options("true")
	opts.ProfileName = "dev"
	opts.Profile.Admission = nil
	source := f.request(f.root, time.Second).Key
	results := make([]queuedResult, 5)
	var wg sync.WaitGroup
	for i := range results {
		wg.Go(func() {
			r, err := RunDirect(context.Background(), opts, source)
			results[i] = queuedResult{r, err}
		})
	}
	wg.Wait()
	for _, got := range results {
		if got.err != nil || got.report.Queue == nil || got.report.ID != results[0].report.ID || got.report.Status != "succeeded" {
			t.Fatalf("direct result %v %+v", got.err, got.report)
		}
	}
	if n := f.executions(t); n != 1 {
		t.Fatalf("executions %d", n)
	}
}

func TestDirectCandidateChangesBeforeAdmission(t *testing.T) {
	for _, name := range []string{"dev", "commit"} {
		t.Run(name, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			opts := f.options("true")
			opts.ProfileName = name
			var once sync.Once
			pressureProbe = func(context.Context) (string, bool) {
				once.Do(func() {
					if err := os.WriteFile(filepath.Join(f.root, "input"), []byte("changed"), 0600); err != nil {
						t.Fatal(err)
					}
				})
				return "", false
			}
			r, err := RunDirect(context.Background(), opts, f.request(f.root, time.Second).Key)
			if err == nil || errors.Is(err, ErrSuperseded) != (name == "dev") || r.Status == "succeeded" {
				t.Fatalf("changed candidate: %+v, %v", r, err)
			}
			if f.executions(t) != 0 {
				t.Fatal("stale steps executed")
			}
		})
	}
}

func TestDeviceIdentityAndPressure(t *testing.T) {
	f := newQueueFixture(t)
	opts := f.options("true")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a, err := directIdentity(ctx, f.root, opts, "one")
	if err != nil {
		t.Fatal(err)
	}
	opts.Env = append(opts.Env, "DVA_BASE=HEAD")
	b, err := directIdentity(ctx, f.root, opts, "one")
	if err != nil || a == b {
		t.Fatalf("base must affect identity: %v", err)
	}
	pressureProbe = func(context.Context) (string, bool) { cancel(); return "memory", true }
	if _, err := waitDevice(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatal("wait ignored cancellation")
	}
}

func TestPressureRecoveryRequiresTwoClearSamples(t *testing.T) {
	oldProbe, oldPoll := pressureProbe, devicePressurePoll
	t.Cleanup(func() { pressureProbe, devicePressurePoll = oldProbe, oldPoll })
	devicePressurePoll = time.Millisecond
	samples := 0
	pressureProbe = func(context.Context) (string, bool) {
		samples++
		if samples == 1 {
			return "low disk", false
		}
		return "", false
	}
	if _, err := waitDevice(t.Context(), Options{}); err != nil {
		t.Fatal(err)
	}
	if samples != 3 {
		t.Fatalf("expected two clear samples after pressure, got %d", samples)
	}
}

func TestDirectHeadMovesDuringRun(t *testing.T) {
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	opts := f.options("git -c user.name=t -c user.email=t@example.invalid commit -q --allow-empty -m moved")
	opts.ProfileName = "commit"
	r, err := RunDirect(context.Background(), opts, f.request(f.root, time.Second).Key)
	if err == nil || r.Status != "stale" {
		t.Fatalf("moved HEAD: %+v %v", r, err)
	}
}

func TestManagedDirectReportsAdmissionForNamedProfiles(t *testing.T) {
	for _, name := range []string{"code", "policy", "dev-check"} {
		t.Run(name, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			opts := f.options(`test -z "${DVA_CI_WAIT_FD+x}"`)
			opts.ProfileName = name
			opts.Env = append(opts.Env, "DVA_CI_WAIT_FD=5")
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			opts.WaitReporter = &WaitReporter{file: w}
			report, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
			_ = w.Close()
			if err != nil || report.Status != "succeeded" {
				t.Fatalf("direct: %s %v", report.Status, err)
			}
			data, err := io.ReadAll(r)
			if err != nil || !regexp.MustCompile(`^wait-v1\nend-v1 [1-9][0-9]*\n$`).Match(data) {
				t.Fatalf("wait events %q: %v", data, err)
			}
		})
	}
}
