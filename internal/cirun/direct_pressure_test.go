//go:build darwin || linux

package cirun

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDirectPressureReadmission(t *testing.T) {
	for _, tc := range []struct {
		name, profile, command string
		secondHold, persistent bool
		wantRuns               int
	}{
		{"recovered", "dev", "true", false, false, 1},
		{"second refusal", "dev", "true", true, false, 0},
		{"still blocked", "dev", "true", false, true, 0},
		{"step failed", "dev", "false", false, false, 1},
		{"commit unchanged", "commit", "true", false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newQueueFixture(t)
			t.Setenv("DVA_RESOURCE_POLICY", f.policy)
			old := devicePressurePoll
			devicePressurePoll = time.Millisecond
			t.Cleanup(func() { devicePressurePoll = old })
			var probes atomic.Int32
			pressureProbe = func(context.Context) (string, bool) {
				n := probes.Add(1)
				// First acquisition: clear before, held after. Recovery needs two
				// clear samples before the second lease and a fresh post-lease probe.
				if n == 2 || tc.secondHold && n == 5 || tc.persistent && n > 2 {
					return "low disk", false
				}
				return "", false
			}
			opts := f.options(tc.command)
			opts.ProfileName = tc.profile
			if tc.persistent {
				opts.Profile.Admission.WaitTimeout = "1s"
			}
			r, err := RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
			if got := f.executions(t); got != tc.wantRuns {
				t.Fatalf("runs %d, want %d: %+v %v", got, tc.wantRuns, r, err)
			}
			switch {
			case tc.persistent:
				var signal strings.Builder
				ReportCheckFailure(&signal, r, err)
				if !errors.Is(err, ErrDirectWait) || signal.Len() != 0 {
					t.Fatalf("expiry %v signaled %q", err, signal.String())
				}
			case tc.wantRuns == 0:
				if !errors.Is(err, errDeviceHeld) {
					t.Fatalf("expected refusal, got %v", err)
				}
			case tc.command == "false":
				if err == nil || r.Status != "failed" {
					t.Fatalf("lost failure: %s %v", r.Status, err)
				}
			default:
				if err != nil || r.Status != "succeeded" || probes.Load() < 5 {
					t.Fatalf("recovery: %s %v, probes %d", r.Status, err, probes.Load())
				}
			}
		})
	}
}

func TestDirectPressureReadmissionStopsOnBusyRoot(t *testing.T) {
	f := newQueueFixture(t)
	t.Setenv("DVA_RESOURCE_POLICY", f.policy)
	held, err := acquire(f.state, f.root, strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	defer held.release()
	old := devicePressurePoll
	devicePressurePoll = time.Millisecond
	t.Cleanup(func() { devicePressurePoll = old })
	var probes atomic.Int32
	pressureProbe = func(context.Context) (string, bool) {
		switch probes.Add(1) {
		case 2, 6:
			return "low disk", false
		default:
			return "", false
		}
	}
	opts := f.options("true")
	opts.ProfileName = "dev"
	opts.Profile.Admission.WaitTimeout = "3s"
	_, err = RunDirect(t.Context(), opts, f.request(f.root, time.Second).Key)
	var busy *BusyError
	if !errors.As(err, &busy) || probes.Load() != 5 || f.executions(t) != 0 {
		t.Fatalf("expected busy after second lease, probes=%d err=%v", probes.Load(), err)
	}
}
