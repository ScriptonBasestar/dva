//go:build darwin || linux || freebsd || netbsd || openbsd

package cirun

import (
	"context"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
	"strings"
	"testing"
	"time"
)

func TestExclusiveStageDrain(t *testing.T) {
	spec := strings.Replace(intakeConfig, "timeout: 1m", "timeout: 30m", 1)
	spec = strings.Replace(spec, "    plain:", "        - name: second\n          run: \"true\"\n          depends_on: [unit]\n    plain:", 1)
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
