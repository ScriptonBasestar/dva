package cirun

import (
	"errors"
	"os"
	"time"
)

const optionalLoadPolicy = "DVA_CI_OPTIONAL_LOAD_POLICY"

// Sample before taking the store lock. Only creation observes the decision:
// an existing live request or terminal result always has precedence.
func optionalLoadDecision(in IntakeRequest, rec QueueRequestRecord, now time.Time, sample func() HostSample) *IntakeResult {
	if in.QueuePurpose != "optional" || rec.QueuePurpose != "optional" ||
		in.Rerun || in.IntakePath == IntakePathWaitHandoff || in.Executor != "" ||
		rec.FederationScope != "" || rec.Estimate.Class != "heavy" {
		return nil
	}
	switch os.Getenv(optionalLoadPolicy) {
	case "", "queue":
		return nil
	case "skip":
		// A protected priority still goes through the normal drain gate.
		if os.Getenv(priorityPolicyEnv) == "purpose" && (rec.QueuePriority == "high" || rec.QueuePriority == "urgent") {
			return nil
		}
	default:
		r := rejected(ReasonInvalidRequest, errors.New(optionalLoadPolicy+" must be queue or skip"))
		return &r
	}
	s, err := ReadSchedule(os.Getenv(ScheduleEnv))
	if err != nil {
		r := rejected(ReasonConfigError, err)
		return &r
	}
	limits, err := estimateLimits(rec.Estimate)
	if err != nil {
		r := rejected(ReasonConfigError, err)
		return &r
	}
	limit, err := s.EffectiveLimit(limits)
	if err != nil {
		r := rejected(ReasonConfigError, err)
		return &r
	}
	gate := s.ForAsyncDrain().Gate(now, true, limit, sample())
	// Focus boundaries, pressure and unavailable metrics remain drain decisions.
	if gate.preclaimHold != holdCPULoad {
		return nil
	}
	return &IntakeResult{State: RequestSkipped, Reason: "optional_cpu_load", Detail: gate.Reason, ExitCode: 1}
}
