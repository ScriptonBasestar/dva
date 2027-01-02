//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

func TestIdleRefreshForTransientUnclaimedAdmission(t *testing.T) {
	for _, tc := range []struct {
		state string
		err   error
		want  bool
	}{
		{DrainContended, context.DeadlineExceeded, true},
		{DrainLoadHigh, errIdleBusy, true},
		{DrainLoadHigh, errIdleExpired, false},
		{DrainLoadHigh, errors.Join(errIdleBusy, resourceadmission.ErrPolicyMismatch), false},
		{DrainSignaled, errIdleBusy, false},
		{DrainContended, resourceadmission.ErrPolicyMismatch, false},
		{DrainContended, errors.Join(context.DeadlineExceeded, resourceadmission.ErrPolicyMismatch), false},
		{DrainSignaled, context.DeadlineExceeded, false},
		{DrainQuarantineBlocked, context.DeadlineExceeded, false},
	} {
		got := unclaimedAdmission(tc.state, tc.err)
		if got.refreshIdle != tc.want || got.kind != outcomeStop || got.retryIdle || got.err != tc.err || got.state != tc.state {
			t.Fatalf("unclaimed admission: %+v, want fresh observation %t", got, tc.want)
		}
	}
	if stopWith(DrainContended, context.DeadlineExceeded).refreshIdle {
		t.Fatal("unrelated contention requested another observation")
	}
}

func TestRollingIdle(t *testing.T) {
	now := time.Now()
	for _, problem := range []string{"busy", "gap", "burst", "unreadable"} {
		var w idleWindow
		if w.add(idlePoint{at: now, percent: -1}) {
			t.Fatal("cumulative sample counted")
		}
		at := now
		for n := 1; n <= 23; n++ {
			at = at.Add(5 * time.Second)
			value := 50
			if n == 11 {
				switch problem {
				case "busy":
					value = 49
				case "gap":
					at = at.Add(time.Minute)
				case "burst":
					at = at.Add(-4 * time.Second)
				case "unreadable":
					value = 101
				}
			}
			if w.add(idlePoint{at: at, percent: value}) != (n == 23) {
				t.Fatalf("%s interval %d", problem, n)
			}
		}
	}
}

func TestIdleReadPropagatesScanError(t *testing.T) {
	want := errors.New("read failed")
	for _, prefix := range []string{"", "cpu load average\nus sy id 1m 5m 15m\n40 10 50 1 2 3\n"} {
		points := make(chan idlePoint, 2)
		reader := io.MultiReader(strings.NewReader(prefix), iotest.ErrReader(want))
		if err := readIdle(t.Context(), reader, points); !errors.Is(err, want) {
			t.Fatalf("read error = %v, want %v", err, want)
		}
	}
}

func TestIdleCandidateReportsRecheckReason(t *testing.T) {
	oldNow, oldHost, oldCPU, oldCounters := queueNow, sampleHost, idleReadCPU, idleReadCounters
	t.Cleanup(func() { queueNow, sampleHost, idleReadCPU, idleReadCounters = oldNow, oldHost, oldCPU, oldCounters })
	now := kst(t, "16:30")
	queueNow = func() time.Time { return now }
	sampleHost = func() HostSample {
		return HostSample{CPUs: 8, Load5: 20, SwapUsed: 20, pressureReason: func() string { return "" }}
	}
	idleReadCounters = func(context.Context, int64) (uint64, bool) { return 7, true }
	s := mustSchedule(t, adrSchedule)
	for _, tc := range []struct {
		idle    int
		ok      bool
		expired bool
		want    string
	}{
		{0, false, false, "CPU idle probe unavailable"},
		{-1, true, false, "CPU idle outside 50-100%: -1%"},
		{101, true, false, "CPU idle outside 50-100%: 101%"},
		{49, true, false, "CPU idle outside 50-100%: 49%"},
		{60, true, true, "idle proof expired"},
	} {
		idleReadCPU = func(context.Context) (int, bool) { return tc.idle, tc.ok }
		until := now.Add(time.Second)
		if tc.expired {
			until = now
		}
		p := &idleProof{mode: modeLoad, until: until, swap: 20, writes: 7}
		d := drainer{sched: s, activeIdle: p}
		h := d.candidateHost(t.Context())
		if !errors.Is(h.Err, errIdleExpired) || !strings.Contains(h.Err.Error(), tc.want) || !p.until.IsZero() {
			t.Fatalf("got %v, want %s and invalidated proof", h.Err, tc.want)
		}
		if errors.Is(h.Err, errIdleProofTTL) != tc.expired {
			t.Fatalf("TTL classification = %v for %q", errors.Is(h.Err, errIdleProofTTL), tc.want)
		}
		if errors.Is(h.Err, errIdleBusy) != (tc.idle == 49) {
			t.Fatalf("unexpected CPU dip classification: %v", h.Err)
		}
	}
}

func TestIdleCandidateSpecificHoldCanContinue(t *testing.T) {
	f := newDrainFixture(t)
	d := drainer{paths: f.paths, activeIdle: &idleProof{until: queueNow().Add(time.Minute)}}
	for _, tc := range []struct {
		reason string
		want   bool
	}{
		{ReasonFlightBusy, true},
		{ReasonWorktreeRetained, true},
		{reasonDockerUnavailable, true},
		{"host load unreadable", false},
		{"swap at or above limit", false},
	} {
		out := d.hold(f.rec, tc.reason, drainNote{})
		if out.kind != outcomeHeld || out.retryIdle != tc.want {
			t.Fatalf("hold %q = %+v, retry idle want %v", tc.reason, out, tc.want)
		}
	}
}

func TestIdleRefreshUsesRemainingObservationBudget(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		left time.Duration
		want time.Duration
		ok   bool
	}{
		{"insufficient", 65*time.Second - time.Nanosecond, 65*time.Second - time.Nanosecond, false},
		{"minimum", 65 * time.Second, 65 * time.Second, true},
		{"original budget", 70 * time.Second, 70 * time.Second, true},
		{"bounded", 10 * time.Minute, 90 * time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deadline, ok := idleRefreshDeadline(now, now.Add(tc.left))
			if ok != tc.ok || deadline.Sub(now) != tc.want {
				t.Fatalf("deadline = %s, allowed = %v", deadline.Sub(now), ok)
			}
		})
	}
	if _, ok := idleRefreshDeadline(now, time.Time{}); ok {
		t.Fatal("missing original deadline allowed")
	}
}

func TestIdleRows(t *testing.T) {
	header := "cpu load average\nus sy id 1m 5m 15m\n"
	row := "40 10 50 100 100 100\n"
	data := header + "80 20 0 1 2 3\n" + strings.Repeat(row, 19) + header + row
	for input, want := range map[string]int{data: 21, data + "bad\n" + row: 21, data + header + "broken\n" + row: 21, header + "bad\n" + row: 0} {
		points := make(chan idlePoint, 30)
		_ = readIdle(t.Context(), strings.NewReader(input), points)
		if len(points) != want {
			t.Fatalf("got %d points, want %d", len(points), want)
		}
		close(points)
		first := true
		for p := range points {
			if (first && p.percent != -1) || (!first && p.percent != 50) {
				t.Fatal(p)
			}
			first = false
		}
	}
}

func TestIdleEligibility(t *testing.T) {
	now := kst(t, "12:00")
	r := QueueRequestRecord{State: RequestPending, QueueIntent: QueueIntent{QueuePurpose: "user"}, RequestedAt: now.Add(-30 * time.Minute), Estimate: RequestEstimate{Class: "heavy", Timeout: "1m", WaitTimeout: "1m"}}
	if !idleEligible(r, now) {
		t.Fatal("aged user request rejected")
	}
	for _, change := range []func(*QueueRequestRecord){
		func(r *QueueRequestRecord) { r.QueuePurpose = "optional" }, func(r *QueueRequestRecord) { r.QueuePurpose = "" },
		func(r *QueueRequestRecord) { r.Attempts++ }, func(r *QueueRequestRecord) { r.RequestedAt = r.RequestedAt.Add(time.Second) },
		func(r *QueueRequestRecord) { r.FederationScope = "any" }, func(r *QueueRequestRecord) { r.Estimate.Class = "light" },
	} {
		v := r
		change(&v)
		if idleEligible(v, now) {
			t.Fatal("ineligible request accepted")
		}
	}
}

func TestIdleDrainRechecksLease(t *testing.T) {
	t.Setenv("DVA_QUEUE_AGED_IDLE", "1")
	for _, at := range []string{"11:00", "17:00", "03:00"} {
		for _, scenario := range []string{"stable", "high_swap", "swap_growth", "swapouts", "busy", "pressure", "expired", "expired_twice", "flight_busy", "dip", "tree_dip", "persistent_dip", "admission_dip", "repeated_admission_dip"} {
			if at == "03:00" && scenario != "high_swap" {
				continue
			}
			t.Run(at+scenario, func(t *testing.T) {
				d := newDrainFixture(t)
				d.opts.SchedulePath = writeSchedule(t, strings.Replace(adrSchedule, `"version": 1`, `"version": 1, "focus_heavy_workers": 2`, 1))
				d.stubRun(t, "succeeded", false)
				if scenario == "flight_busy" {
					held, err := tryFlight(d.paths.State, d.rec.Key)
					if err != nil {
						t.Fatal(err)
					}
					defer releaseLock(held)
				}
				now := kst(t, at)
				setNow := d.setClock(now)
				if _, err := d.store.update(d.rec.ID, func(r *QueueRequestRecord) error {
					r.RequestedAt = now.Add(-2 * time.Hour)
					r.QueuePurpose = "user"
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				start, read, probe, acq := beginIdle, idleReadCounters, idleReadCPU, drainAcquire
				t.Cleanup(func() { beginIdle, idleReadCounters, idleReadCPU = start, read, probe })
				admitted := false
				observations := 0
				swap, load := int64(20), 80.0
				if scenario == "high_swap" || scenario == "swap_growth" || scenario == "swapouts" || scenario == "pressure" {
					swap, load = 16<<30, 0.1
				}
				sampleHost = func() HostSample {
					used := swap
					if admitted && scenario == "swap_growth" {
						used++
					}
					return HostSample{CPUs: 8, Load5: load, SwapUsed: used, pressureReason: func() string {
						if admitted && scenario == "pressure" {
							return memoryWarning
						}
						return ""
					}}
				}
				beginIdle = func(d *drainer, _ context.Context, mode string, now time.Time, records []QueueRequestRecord) (*idleProof, <-chan idlePoint) {
					observations++
					if !d.idleTarget(records, now) {
						t.Fatal("missing heavy target")
					}
					ch := make(chan idlePoint, 14)
					end := time.Now()
					for i := 13; i >= 0; i-- {
						idle := 60
						if i == 12 {
							idle = 40
						}
						ch <- idlePoint{at: end.Add(-time.Duration(i) * 5 * time.Second), percent: idle}
					}
					close(ch)
					return &idleProof{mode: mode, swap: swap, writes: 7}, ch
				}
				idleReadCounters = func(context.Context, int64) (uint64, bool) {
					if admitted && scenario == "swapouts" {
						return 8, true
					}
					return 7, true
				}
				probes := 0
				idleReadCPU = func(context.Context) (int, bool) {
					probes++
					if scenario == "admission_dip" && probes == 3 || scenario == "repeated_admission_dip" && probes%3 == 0 {
						return 44, true
					}
					if scenario == "persistent_dip" || scenario == "dip" && probes == 1 || scenario == "tree_dip" && probes == 2 {
						return 5, true
					}
					if admitted && scenario == "busy" {
						return 49, true
					}
					return 50, true
				}
				drainAcquire = func(ctx context.Context, dir string, p resourceadmission.Policy, digest, class, priority string, share resourceadmission.Share) (*resourceadmission.Lease, error) {
					if !share.RequireIdle || class != "heavy" {
						t.Fatal("unrestricted admission")
					}
					if scenario == "expired" && !admitted {
						setNow(now.Add(time.Minute))
					}
					if scenario == "expired_twice" {
						setNow(now.Add(time.Duration(observations) * time.Minute))
					}
					admitted = true
					return acq(ctx, dir, p, digest, class, priority, share)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
				defer cancel()
				doc := d.drain(t, ctx)
				rec := d.record(t)
				if scenario == "repeated_admission_dip" {
					if observations != 2 || probes != 6 || admitted || d.runCalls != 0 || rec.State != RequestPending ||
						!rec.FirstClaimedAt.IsZero() || rec.LeaseClaim != "" || rec.Attempts != 0 || rec.LastDrainReason() != idleBusyReason ||
						len(rec.DrainAttempts) == 0 || rec.DrainAttempts[len(rec.DrainAttempts)-1].PreclaimHold != holdCPULoad {
						t.Fatalf("unexpected admission dip handling: observations=%d probes=%d doc=%+v record=%+v", observations, probes, doc, rec)
					}
					return
				}
				if scenario == "persistent_dip" {
					if observations != 2 || admitted || d.runCalls != 0 || rec.State != RequestPending || rec.Attempts != 0 ||
						doc.IdleCandidateReason != "load" || len(rec.DrainAttempts) == 0 || rec.DrainAttempts[len(rec.DrainAttempts)-1].PreclaimHold != holdCPULoad {
						t.Fatalf("unexpected repeated CPU dip handling: observations=%d doc=%+v record=%+v", observations, doc, rec)
					}
					return
				}
				if scenario == "flight_busy" {
					if admitted || d.runCalls != 0 || doc.IdleCandidate != rec.ID || doc.IdleCandidateResult != "held" || doc.IdleCandidateReason != ReasonFlightBusy {
						t.Fatalf("missing idle hold diagnostic: %+v", doc)
					}
					return
				}
				if !admitted {
					t.Fatalf("did not reach admission: %+v", doc)
				}
				if scenario == "stable" || scenario == "high_swap" || scenario == "expired" || scenario == "dip" || scenario == "tree_dip" || scenario == "admission_dip" {
					if d.runCalls != 1 || d.runs[0].HeldLease.WorkerCap != 2 || doc.IdleHeavyRequest != rec.ID || doc.IdleCandidate != rec.ID || doc.IdleCandidateResult != "ran" || rec.State != RequestPass {
						t.Fatalf("missing bounded run: %+v", doc)
					}
					if scenario != "stable" && scenario != "high_swap" && observations != 2 {
						t.Fatalf("observations = %d, want one fresh qualification", observations)
					}
				} else if d.runCalls != 0 || rec.Attempts != 0 || rec.State != RequestPending || rec.LeaseClaim != "" {
					t.Fatalf("stale proof: %+v", doc)
				}
				if scenario == "expired_twice" && observations != 2 {
					t.Fatalf("observations = %d, want at most one refresh", observations)
				}
			})
		}
	}
}

func TestAgedSwapObservationIsNotPermission(t *testing.T) {
	t.Setenv("DVA_QUEUE_AGED_IDLE", "1")
	s := mustSchedule(t, adrSchedule)
	s.asyncDrain, s.FocusHeavyWorkers = true, 2
	h := HostSample{CPUs: 8, Load5: 0.1, SwapUsed: s.Load.MaxSwapUsedBytes, pressureReason: func() string { return "" }}
	d := drainer{sched: s, host: h, policy: resourceadmission.Policy{MaxHeavy: 1}}
	for _, at := range []string{"03:00", "11:00", "17:00"} {
		now := kst(t, at)
		mode := s.ModeAt(now)
		rows := []QueueRequestRecord{{State: RequestPending, QueueIntent: QueueIntent{QueuePurpose: "required"}, RequestedAt: now.Add(-30 * time.Minute), Estimate: RequestEstimate{Class: "heavy", Timeout: "1m", WaitTimeout: "1m"}}}
		if !d.observeSwapIdle(mode, now, rows) || d.recoveryBudget(mode, now, rows) != 5*time.Minute || s.Gate(now, true, 0, h).Start {
			t.Fatalf("%s: expected observation only", mode)
		}
		rows[0].RequestedAt = now.Add(-time.Minute)
		if d.observeSwapIdle(mode, now, rows) {
			t.Fatal("new job qualified")
		}
	}
	d.policy.MaxHeavy = 2
	if d.idleEnabled() {
		t.Fatal("nonexclusive policy")
	}
	d.policy.MaxHeavy = 1
	t.Setenv("DVA_QUEUE_AGED_IDLE", "0")
	if d.idleEnabled() {
		t.Fatal("disabled recovery")
	}
}

// Exercise contention at the lease boundary without a timer, a synthetic idle
// stream or an assumption about how many times selection can retry.
func TestOpenWindowIdleAdmissionDeadline(t *testing.T) {
	now := kst(t, "03:00")
	s := mustSchedule(t, adrSchedule)
	s.asyncDrain, s.FocusHeavyWorkers = true, 2
	used := s.Load.MaxSwapUsedBytes + 1
	oldNow, oldHost, oldCPU, oldCounters, oldAcquire := queueNow, sampleHost, idleReadCPU, idleReadCounters, drainAcquire
	t.Cleanup(func() {
		queueNow, sampleHost, idleReadCPU, idleReadCounters, drainAcquire = oldNow, oldHost, oldCPU, oldCounters, oldAcquire
	})
	queueNow = func() time.Time { return now }
	sampleHost = func() HostSample {
		return HostSample{CPUs: 8, Load5: 1, SwapUsed: used, pressureReason: func() string { return "" }}
	}
	probed, attempted := false, false
	idleReadCPU = func(context.Context) (int, bool) { probed = true; return 70, true }
	idleReadCounters = func(context.Context, int64) (uint64, bool) { return 7, true }
	drainAcquire = func(ctx context.Context, _ string, _ resourceadmission.Policy, _, _, _ string, share resourceadmission.Share) (*resourceadmission.Lease, error) {
		deadline, ok := ctx.Deadline()
		if attempted || !probed || !share.RequireIdle || !ok || time.Until(deadline) > time.Second {
			t.Fatal("expected one bounded idle acquisition after a fresh probe")
		}
		attempted = true
		return nil, context.DeadlineExceeded
	}
	d := drainer{sched: s, activeIdle: &idleProof{mode: modeOpen, until: now.Add(30 * time.Second), swap: used, writes: 7}}
	pick := drainDecision{Mode: modeOpen, Deadline: now.Add(5 * time.Hour), Remaining: time.Minute}
	lease, state, err := d.admit(t.Context(), true, drainConfig{class: "heavy"}, pick, QueueRequestRecord{})
	if !attempted || lease != nil || state != DrainContended || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("contention: attempted=%t lease=%v state=%s err=%v", attempted, lease, state, err)
	}
}
