package cirun

import (
	"fmt"
	"path/filepath"
	"strings"
)

const queueGiB uint64 = 1 << 30

// Use the host free-space decline as a conservative cold-start estimate.
// Require the observed growth plus the normal 5 GiB safety margin. If Cargo
// kept the prior build, reserve room for the remaining fraction of the run.
func retrySpace(r QueueRequestRecord, prior Report, warm bool) uint64 {
	const floor = 5 * queueGiB
	req := prior.Request
	if req == nil || req.ID != r.ID || req.Attempt != r.Attempts || req.Head != r.Head || req.Base != r.Base ||
		prior.Status != "canceled" || !strings.Contains(prior.Error, "critical device pressure: less than 2 GiB disk space available") {
		return floor
	}
	if req.DiskFreeBefore <= 2*queueGiB {
		return 2 * floor
	}
	growth := req.DiskFreeBefore - 2*queueGiB
	if warm {
		var done uint64
		for _, s := range prior.Steps {
			if s.Status == "succeeded" {
				done++
			}
		}
		left := uint64(len(prior.Steps)) - done
		if left < done {
			growth = growth / done * left
		}
	}
	if growth > ^uint64(0)-floor {
		return ^uint64(0)
	}
	return max(floor+growth, 2*floor)
}

func (n drainNote) priorReport() Report {
	if n.prior != nil {
		return *n.prior
	}
	return Report{}
}

func (d *drainer) diskHold(r QueueRequestRecord, prior Report) string {
	if !pressureSupported() {
		return ""
	}
	free, err := queueSpace(d.dirs.Worktrees)
	if err != nil {
		return fmt.Sprintf("queue disk probe failed: %v", err)
	}
	warm := false
	if req := prior.Request; req != nil && req.RetryKey != "" && !r.Fresh {
		slot := d.dirs.retrySlot(drainTreeHash(r.CommonDir), r.ID, req.RetryKey)
		warm = privateCheckoutDir(slot.dir) && cargoArtifacts(filepath.Join(slot.dir, slot.key))
	}
	if need := retrySpace(r, prior, warm); free < need {
		return fmt.Sprintf("queue disk space: %d MiB available, %d MiB required before start", free>>20, need>>20)
	}
	return ""
}
