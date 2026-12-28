package resourceadmission

import (
	"errors"
	"fmt"
	"runtime"
)

// QueuePool is the pool of leases the queue and the host's scheduled runner
// take (dva TASK-638, ADR-0013 section 3). Their running total keeps within
// QueueCoreShare cores and QueuePointShare points; a lease without a pool
// (a person's run) is held to neither.
const QueuePool = "queue"

// ReasonExceedsQueueShare names a queue job that can never fit the share.
const ReasonExceedsQueueShare = "exceeds_queue_share"

// The two limits a queue job can exceed, named in QueueShareError.Limit.
const (
	QueueLimitCores  = "cores"
	QueueLimitPoints = "points"
)

// numCPU is runtime.NumCPU; a variable so tests can fix the host size.
var numCPU = runtime.NumCPU

// QueueCoreShare is the queue's core share: max(1, NumCPU/2). dva computes it
// on the host; it is not a policy field, because the policy decodes with
// DisallowUnknownFields and every admission on the host reads it.
func QueueCoreShare() int {
	return max(1, numCPU()/2)
}

// QueuePointShare is the queue's point share: floor(capacity/2), from the
// policy so the policy schema does not grow. With an odd capacity the share
// rounds down, so a heavy weight above it never fits the queue.
func QueuePointShare(p Policy) int {
	return p.Capacity / 2
}

// QueueCores is the cores a queue lease declares: declared when positive,
// otherwise 1 for light and the whole core share for heavy (ADR-0013 section
// 3).
func QueueCores(class string, declared int) int {
	if declared > 0 {
		return declared
	}
	if class == "heavy" {
		return QueueCoreShare()
	}
	return 1
}

// QueueShareError is a queue job larger than a share: it would never be
// admitted, so it is refused before it waits.
type QueueShareError struct {
	// Limit is QueueLimitCores or QueueLimitPoints.
	Limit string
	Want  int
	Share int
}

func (e *QueueShareError) Error() string {
	return fmt.Sprintf("%s: the job declares %d %s but the queue share is %d", ReasonExceedsQueueShare, e.Want, e.Limit, e.Share)
}

// CheckQueueShare reports a *QueueShareError when a queue job of this class
// and core count can never fit the queue share, cores checked first.
func CheckQueueShare(p Policy, class string, cores int) error {
	if cores < 1 {
		return errors.New("queue lease cores must be a positive integer")
	}
	weight := p.Weights[class]
	if weight < 1 {
		return errors.New("unknown resource class")
	}
	if share := QueueCoreShare(); cores > share {
		return &QueueShareError{Limit: QueueLimitCores, Want: cores, Share: share}
	}
	if share := QueuePointShare(p); weight > share {
		return &QueueShareError{Limit: QueueLimitPoints, Want: weight, Share: share}
	}
	return nil
}

// QueueWorkerLimit is a queue lease's worker total: min(worker_limits[class]
// when set, cores).
func QueueWorkerLimit(p Policy, class string, cores int) int {
	if limit := p.WorkerLimits[class]; limit > 0 && limit < cores {
		return limit
	}
	return cores
}

// Share places a lease in a pool. The zero value is an ordinary lease that
// only the policy's capacity, max_running and max_heavy admit.
type Share struct {
	// Pool is QueuePool or empty.
	Pool string
	// Cores is the declared core count; positive in the queue pool, zero
	// otherwise.
	Cores int
	// RequireIdle restricts this acquisition to an idle host. It does not
	// change the host policy or the fingerprint shared with other processes.
	RequireIdle bool
	// AllowBackgroundLight narrows the idle requirement to allow one
	// confirmed, single-core background queue lease alongside this request.
	AllowBackgroundLight bool
}

func (s Share) check(p Policy, class string) error {
	switch s.Pool {
	case "":
		if s.Cores != 0 {
			return errors.New("resource lease cores apply only to the queue pool")
		}
		return nil
	case QueuePool:
		return CheckQueueShare(p, class, s.Cores)
	default:
		return fmt.Errorf("unknown resource pool %q", s.Pool)
	}
}
