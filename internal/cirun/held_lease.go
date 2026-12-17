package cirun

import (
	"errors"
	"fmt"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// applyHeldLease does to opts what the profile admission path does after it
// is admitted, for a lease the caller already holds: steps are supervised and
// the queue worker total (dva TASK-638 «CPU 몫») bounds them. It returns the
// receipt's admission observation, outcome "held".
func applyHeldLease(opts *Options, held *HeldLease) (*AdmissionObservation, error) {
	if held.Lease == nil {
		return nil, errors.New("held resource lease is missing")
	}
	if held.Cores < 1 {
		return nil, errors.New("held resource lease cores must be a positive integer")
	}
	opts.Env = setCIEnvironment(opts.Env, "DVA_RESOURCE_SUPERVISED", "1")
	total := resourceadmission.QueueWorkerLimit(held.Policy, held.Class, held.Cores)
	if held.WorkerCap > 0 && (total < 1 || held.WorkerCap < total) {
		total = held.WorkerCap
	}
	applyWorkerTotal(opts, total)
	return &AdmissionObservation{Class: held.Class, Priority: "background", Outcome: "held", ClaimID: held.Lease.ID()}, nil
}

// refuseHeldHostSlot rejects a host_slot step in a run under a held lease
// before any host_slot resolution. The drain runs only profiles with
// admission, which config validation refuses to combine with host_slot
// (ISSUE-626), so such a step is a caller error, not a slot the held lease
// could stand in for.
func refuseHeldHostSlot(opts Options) error {
	if opts.HeldLease == nil {
		return nil
	}
	for _, step := range opts.Profile.Steps {
		if step.HostSlot {
			return fmt.Errorf("held resource lease cannot run host_slot step %q", step.Name)
		}
	}
	return nil
}

// applyWorkerTotal bounds the profile's parallelism by an admitted worker
// total and gives each step its share in DVA_RESOURCE_WORKER_LIMIT. A total
// below one leaves the profile unbounded, as an absent worker_limits entry
// always has.
func applyWorkerTotal(opts *Options, total int) {
	if total < 1 || len(opts.Profile.Steps) == 0 {
		return
	}
	opts.Profile.MaxParallel = min(opts.Profile.MaxParallel, total)
	// ResolveCIProfile defaults max_parallel to 1; a hand-built profile may
	// leave it 0, which must not divide by zero.
	perStep := max(1, total/max(1, min(opts.Profile.MaxParallel, len(opts.Profile.Steps))))
	opts.Env = setCIEnvironment(opts.Env, "DVA_RESOURCE_WORKER_LIMIT", fmt.Sprint(perStep))
}
