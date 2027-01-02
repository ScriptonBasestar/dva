//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"fmt"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
	"strings"
	"testing"
	"time"
)

func TestExclusiveStageDrain(t *testing.T) {
	spec := strings.Replace(intakeConfig, "timeout: 1m", "timeout: 30m", 1)
	spec = strings.Replace(spec, "    plain:", "        - name: second\n          run: \"true\"\n          depends_on: [unit]\n    plain:", 1)
	// Even with sufficient points, an explicit full reservation can only yield between stages.
	spec = strings.Replace(spec, "class: heavy", fmt.Sprintf("class: heavy\n        cores: %d", resourceadmission.QueueCoreShare()), 1)
	d := newDrainFixtureWith(t, map[string]string{"dva.yml": spec})
	light := newIntakeFixture(t, map[string]string{"dva.yml": strings.Replace(intakeConfig, "class: heavy", "class: light", 1)})
	light.store = d.store
	child := light.recorded(t, IntakeRequest{})
	var parentID string
	var nested bool
	original := drainRun
	drainRun = func(ctx context.Context, opts Options) (Report, error) {
		switch opts.Request.ID {
		case d.rec.ID:
			parentID = opts.HeldLease.Lease.ID()
		case child.ID:
			nested = d.record(t).State == RequestRunning && parentID != "" && parentID == opts.HeldLease.Lease.ID() && opts.HeldLease.WorkerCap == 1
		}
		return original(ctx, opts)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute*20)
	defer cancel()
	doc := d.drain(t, ctx)
	if !nested || doc.Processed.Ran != 2 || doc.State != DrainIdle || d.record(t).State != RequestPass {
		t.Fatalf("nested=%v doc=%+v parent=%+v", nested, doc, d.record(t))
	}
	got, err := d.store.Get(child.ID)
	if err != nil || got.State != RequestPass {
		t.Fatalf("child=%+v err=%v", got, err)
	}
}

func TestIndependentParallelDrain(t *testing.T) {
	if resourceadmission.QueueCoreShare() < 2 {
		t.Skip("parallel admission requires two queue cores")
	}
	spec := strings.Replace(intakeConfig, "timeout: 1m", "timeout: 30m", 1)
	spec = strings.Replace(spec, "class: heavy", "class: heavy\n        cores: 1", 1)
	d := newDrainFixtureWith(t, map[string]string{"dva.yml": spec})
	writeIntakeFile(t, d.opts.PolicyPath, strings.Replace(drainTestPolicyJSON, `"capacity":4`, `"capacity":6`, 1))
	light := newIntakeFixture(t, map[string]string{"dva.yml": strings.Replace(intakeConfig, "class: heavy", "class: light", 1)})
	light.store = d.store
	child := light.recorded(t, IntakeRequest{})
	sibling := make(chan string, 1)
	original := drainRun
	drainRun = func(ctx context.Context, opts Options) (Report, error) {
		switch opts.Request.ID {
		case d.rec.ID:
			select {
			case id := <-sibling:
				if id == "" || id == opts.HeldLease.Lease.ID() {
					t.Error("parallel run needs an independent claim")
				}
			case <-time.After(10 * time.Second):
				t.Error("light did not start while heavy active")
			}
		case child.ID:
			sibling <- opts.HeldLease.Lease.ID()
		}
		return original(ctx, opts)
	}
	doc := d.drain(t, t.Context())
	if doc.Processed.Ran != 2 || doc.State != DrainIdle || d.record(t).State != RequestPass {
		t.Fatalf("doc=%+v parent=%+v", doc, d.record(t))
	}
	got, err := d.store.Get(child.ID)
	if err != nil || got.State != RequestPass {
		t.Fatalf("child=%+v err=%v", got, err)
	}
}

func TestRequiredLightSurvivesHeavySupersession(t *testing.T) {
	for _, mode := range []string{"stage", "parallel"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "parallel" && resourceadmission.QueueCoreShare() < 2 {
				t.Skip("two queue cores required")
			}
			spec := strings.Replace(intakeConfig, "timeout: 1m", "timeout: 30m", 1)
			spec = strings.Replace(spec, "    plain:", "        - name: second\n          run: \"true\"\n          depends_on: [unit]\n    plain:", 1)
			spec = strings.Replace(spec, "class: heavy", "class: heavy\n        cores: 1", 1)
			d := newDrainFixtureWith(t, map[string]string{"dva.yml": spec})
			if mode == "stage" {
				writeIntakeFile(t, d.opts.PolicyPath, strings.Replace(drainTestPolicyJSON, `"max_running":3`, `"max_running":1`, 1))
			}
			_, err := d.store.update(d.rec.ID, func(r *QueueRequestRecord) error {
				r.QueuePurpose = "optional"
				r.QueueSeries = "topic"
				// Exercise supersession after the heavy parent starts, independently
				// of the default priority of required light work.
				r.QueuePriority, r.PrioritySource = "high", "request"
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			light := newIntakeFixture(t, map[string]string{"dva.yml": strings.Replace(intakeConfig, "class: heavy", "class: light", 1)})
			light.store = d.store
			child := light.recorded(t, IntakeRequest{Priority: "normal", QueueIntent: QueueIntent{QueuePurpose: "required"}})
			parent := make(chan context.Context, 1)
			original := drainRun
			drainRun = func(ctx context.Context, opts Options) (Report, error) {
				if opts.Request.ID == child.ID {
					_, err := d.store.update(d.rec.ID, func(r *QueueRequestRecord) error { r.InterruptBy = "20261230T111717Z-12345678"; return nil })
					if err != nil {
						t.Error(err)
					}
					select {
					case heavy := <-parent:
						select {
						case <-heavy.Done():
						case <-time.After(5 * time.Second):
							t.Error("heavy was not interrupted")
						}
					case <-time.After(5 * time.Second):
						t.Error("heavy was not running")
					}
					if ctx.Err() != nil {
						t.Errorf("independent light inherited %v", context.Cause(ctx))
					}
					return original(ctx, opts)
				}
				parent <- ctx
				if mode == "stage" {
					step, cancel := context.WithTimeout(ctx, 30*time.Minute)
					defer cancel()
					step = context.WithValue(step, resourceCleanupKey{}, &resourceCleanupTracker{lease: opts.HeldLease.Lease})
					if err := ctx.Value(stageKey{}).(stageTurn)(step); err != nil {
						t.Error(err)
					}
				}
				select {
				case <-ctx.Done():
				case <-time.After(8 * time.Second):
					t.Error("missing heavy cancellation")
				}
				return Report{}, ctx.Err()
			}
			doc := d.drain(t, t.Context())
			got, err := d.store.Get(child.ID)
			if err != nil || got.State != RequestPass || d.record(t).State != RequestCancelled || doc.Processed.Ran != 2 {
				t.Fatalf("child=%s err=%v parent=%s doc=%+v", got.State, err, d.record(t).State, doc)
			}
		})
	}
}

// Hold the heavy open until two independent light receipts have been
// started. Each new light must see the preceding light already settled.
func TestRefillPairedQueue(t *testing.T) {
	if resourceadmission.QueueCoreShare() < 2 {
		t.Skip("two queue cores required")
	}
	spec := strings.Replace(intakeConfig, "timeout: 1m", "timeout: 10m", 1)
	d := newDrainFixtureWith(t, map[string]string{"dva.yml": spec})
	var children []string
	for range 2 {
		f := newIntakeFixture(t, map[string]string{"dva.yml": strings.Replace(intakeConfig, "class: heavy", "class: light", 1)})
		f.store = d.store
		children = append(children, f.recorded(t, IntakeRequest{}).ID)
	}
	started := make(chan string, 2)
	original := drainRun
	drainRun = func(ctx context.Context, opts Options) (Report, error) {
		if opts.Request.ID == d.rec.ID {
			share := resourceadmission.QueueCoreShare()
			if opts.HeldLease.Cores != share-min(2, share/2) {
				t.Errorf("heavy reserved %d of %d", opts.HeldLease.Cores, share)
			}
			for range children {
				select {
				case id := <-started:
					if id == "" || id == opts.HeldLease.Lease.ID() {
						t.Error("missing independent light lease")
					}
				case <-time.After(12 * time.Second):
					t.Error("light lane did not refill")
					return Report{}, context.DeadlineExceeded
				}
			}
		} else {
			if opts.HeldLease.WorkerCap != 1 {
				t.Error("uncapped light worker")
			}
			for _, id := range children {
				if id != opts.Request.ID {
					other, err := d.store.Get(id)
					if err != nil || other.State == RequestRunning {
						t.Errorf("overlapping light claims: %v", err)
					}
				}
			}
			started <- opts.HeldLease.Lease.ID()
		}
		return original(ctx, opts)
	}
	doc := d.drain(t, t.Context())
	if doc.State != DrainIdle || doc.Processed.Ran != 3 || d.record(t).State != RequestPass {
		t.Fatalf("doc=%+v", doc)
	}
	for _, id := range children {
		got, err := d.store.Get(id)
		if err != nil || got.State != RequestPass {
			t.Fatalf("light=%s err=%v", got.State, err)
		}
	}
}
