package resourceadmission

import (
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// NodeProbe is created by the CI runner, never parsed from an ambient directory.
type NodeProbe struct {
	Runner, Directory string
	Limit             int
}

// NodeObservation separates process counts (including launchers), cooperative
// worker markers and per-process CPU. Missing worker markers are not zero.
type NodeObservation struct {
	Origin
	Step         string  `json:"step"`
	Runner       string  `json:"runner,omitempty"`
	Limit        int     `json:"worker_limit,omitempty"`
	Samples      int     `json:"node_samples"`
	Peak         int     `json:"peak_node_processes"`
	PeakWorkers  int     `json:"peak_worker_processes,omitempty"`
	WorkerCheck  string  `json:"worker_check"`
	SinglePeak   float64 `json:"peak_single_process_cores,omitempty"`
	SingleExcess bool    `json:"single_process_excess,omitempty"`
}

func (s *intervalStats) sampleNodes(now time.Time, current map[processKey]float64, nodes []processKey, limit int) {
	if len(nodes) == 0 {
		return
	}
	n := &s.node
	n.Samples++
	n.Peak = max(n.Peak, len(nodes))
	workers := 0
	gap := now.Sub(s.at)
	for _, id := range nodes {
		if s.workerDir != "" {
			// Only count live group members. No directory scan, argv or environment capture.
			fi, err := os.Lstat(filepath.Join(s.workerDir, strconv.Itoa(id.pid)))
			if err == nil && fi.Mode().IsRegular() && fi.Size() == 0 {
				workers++
			}
		}
		if old, ok := s.previous[id]; ok && gap >= 400*time.Millisecond && gap <= 650*time.Millisecond {
			n.SinglePeak = max(n.SinglePeak, (current[id]-old)/gap.Seconds())
		}
	}
	n.PeakWorkers = max(n.PeakWorkers, workers)
	n.SingleExcess = limit > 0 && n.SinglePeak > float64(limit)
	n.WorkerCheck = "unknown"
	if limit > 0 && n.PeakWorkers > 0 {
		n.WorkerCheck = "observed_within_limit"
		if n.PeakWorkers > limit {
			n.WorkerCheck = "exceeds_limit"
		}
	}
}
