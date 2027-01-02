//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestQueueConfiguredReplacement(t *testing.T) {
	t.Parallel()
	pick, err := drainPick(mustSchedule(t, adrSchedule), kst(t, "17:00"), true, heavyLimits(time.Minute), HostSample{CPUs: 4, Load5: 2})
	if err != nil || pick.Start || pick.preclaimHold != holdCPULoad {
		t.Fatalf("load hold: %+v, %v", pick, err)
	}
	for _, mode := range []string{"latest-pending", "latest-only", "all", "required", "user", "manual"} {
		t.Run(mode, func(t *testing.T) {
			policy := "latest-pending"
			if mode == "latest-only" {
				policy = mode
			}
			spec := strings.Replace(intakeConfig, "    full:\n", "    full:\n      queue_policy: "+policy+"\n      queue_priority: low\n      queue_debounce: 10m\n      queue_max_wait: 1h\n", 1)
			f := newIntakeFixture(t, map[string]string{"dva.yml": spec})
			var ids []string
			var oldest time.Time
			for i, label := range []string{"a1", "a2", "a3", "a4", "a5"} {
				writeTreeFile(t, f.root+"/src/input", label)
				commitIntakeFixture(t, f.root, label)
				in := IntakeRequest{Head: headOf(t, f.root)}
				if mode == "required" || mode == "user" {
					in.QueuePurpose = mode
				}
				if mode == "all" {
					in.Policy = mode
				}
				result := f.submit(t, in)
				if result.Intake != IntakeRecorded || result.Detail != "" {
					t.Fatalf("submit: %+v", result)
				}
				id := result.Record.ID
				ids = append(ids, id)
				switch i {
				case 0:
					if _, err := f.store.markRunning(id, "lease", drainNote{}, time.Now()); err != nil {
						t.Fatal(err)
					}
				case 1:
					oldest = result.Record.RequestedAt
					if err := f.store.noteUnclaimed(id, pick.Reason, drainNote{preclaimHold: pick.preclaimHold}, time.Now()); err != nil {
						t.Fatal(err)
					}
					if dupe := f.submit(t, in); dupe.Intake != IntakeLive || dupe.Record.ID != id {
						t.Fatalf("duplicate: %+v", dupe)
					}
				}
			}
			if mode == "manual" {
				if n, err := f.store.Supersede(context.Background(), ids[4], true); err != nil || n != 1 {
					t.Fatalf("manual interrupt %d: %v", n, err)
				}
			}
			for i, id := range ids {
				r, err := f.store.Get(id)
				if err != nil {
					t.Fatal(err)
				}
				protected := mode == "all" || mode == "user"
				if i == 0 {
					if r.State != RequestRunning || (r.InterruptBy != "") != (mode == "latest-only" || mode == "manual") {
						t.Fatalf("running: %+v", r)
					}
				} else if protected || i == 4 {
					wantPriority := "low"
					if mode == "user" {
						wantPriority = "high"
					}
					if r.State != RequestPending || r.QueuePriority != wantPriority {
						t.Fatalf("pending: %+v", r)
					}
					if !protected && (!r.FirstQueuedAt.Equal(oldest) || r.QueueDebounce != 10*time.Minute || r.QueueMaxWait != time.Hour) {
						t.Fatalf("age: %+v", r)
					}
				} else if r.ReplacementID() != ids[i+1] {
					t.Fatalf("missing successor: %+v", r)
				}
			}
		})
	}
}
