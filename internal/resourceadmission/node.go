package resourceadmission

import (
	"io"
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
	Step            string  `json:"step"`
	Runner          string  `json:"runner,omitempty"`
	Limit           int     `json:"worker_limit,omitempty"`
	Samples         int     `json:"node_samples"`
	Peak            int     `json:"peak_node_processes"`
	PeakWorkers     int     `json:"peak_worker_processes,omitempty"`
	Outside         int     `json:"peak_marked_outside_group,omitempty"`
	Missing         string  `json:"unobserved_reason,omitempty"`
	Incomplete      bool    `json:"marker_scan_incomplete,omitempty"`
	WorkerSustained bool    `json:"sustained_worker_excess,omitempty"`
	CPUSustained    bool    `json:"sustained_command_cpu_excess,omitempty"`
	WorkerCheck     string  `json:"worker_check"`
	SinglePeak      float64 `json:"peak_single_process_cores,omitempty"`
	SingleExcess    bool    `json:"single_process_excess,omitempty"`
}

func (s *intervalStats) sampleNodes(now time.Time, current map[processKey]float64, nodes []processKey, limit int) {
	inside, extra := s.scanWorkers(current, nodes, markedChild)
	if len(nodes)+extra == 0 {
		s.workerSince = time.Time{}
		return
	}
	n := &s.node
	n.Samples++
	n.Peak = max(n.Peak, len(nodes)+extra)
	n.Outside = max(n.Outside, extra)
	workers := inside + extra
	gap := now.Sub(s.at)
	for _, id := range nodes {
		if old, ok := s.previous[id]; ok && gap >= 400*time.Millisecond && gap <= 650*time.Millisecond {
			n.SinglePeak = max(n.SinglePeak, (current[id]-old)/gap.Seconds())
		}
	}
	if limit <= 0 || workers <= limit {
		s.workerSince = time.Time{}
	} else if s.workerSince.IsZero() || gap < 400*time.Millisecond || gap > 650*time.Millisecond {
		s.workerSince = now
	} else if now.Sub(s.workerSince) >= 2*time.Second && s.at.Sub(s.workerSince) < 2*time.Second {
		n.WorkerSustained = true
		s.mark(now)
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

// A timeout wrapper may launch a new process group. Only count advertised
// live Node descendants; never broaden the CPU sampler or cleanup domain.
func (s *intervalStats) scanWorkers(current map[processKey]float64, nodes []processKey, verify func(int, processKey) bool) (inside, outside int) {
	if s.workerDir == "" {
		return 0, 0
	}
	var root processKey
	for k := range current {
		if k.pid == s.leader {
			root = k
			break
		}
	}
	dir, err := openMarkerDir(s.workerDir)
	if err != nil {
		s.node.Incomplete = true
		return 0, 0
	}
	defer func() {
		if err := dir.Close(); err != nil {
			s.node.Incomplete = true
		}
	}()
	names, err := dir.Readdirnames(65)
	if err != nil && err != io.EOF || len(names) > 64 {
		s.node.Incomplete = true
		return 0, 0
	}
next:
	for _, name := range names {
		pid, err := strconv.ParseInt(name, 10, 32)
		if err != nil || pid < 1 || strconv.FormatInt(pid, 10) != name || !regularMarker(dir, name) {
			continue
		}
		for _, id := range nodes {
			if id.pid == int(pid) {
				inside++
				continue next
			}
		}
		if root.birth != 0 && root.pid > 1 && verify(int(pid), root) {
			outside++
		}
	}
	return inside, outside
}

func (s *intervalStats) nodeResult(kind string) NodeObservation {
	n := s.node
	n.CPUSustained = kind == "sustained"
	if n.WorkerCheck == "" {
		n.WorkerCheck = "unknown"
	}
	if n.Incomplete && n.WorkerCheck != "exceeds_limit" {
		n.WorkerCheck = "unknown"
	}
	if n.WorkerCheck == "unknown" {
		switch {
		case n.Runner == "":
			n.Missing = "runner_unknown"
		case !intervalSupported && s.leader == 0:
			n.Missing = "sampler_unsupported"
		case s.workerDir == "":
			n.Missing = "probe_unavailable"
		case n.Incomplete:
			n.Missing = "marker_scan_incomplete"
		case n.Samples == 0:
			n.Missing = "no_live_node_sample"
		case n.PeakWorkers == 0:
			n.Missing = "no_live_worker_marker"
		default:
			n.Missing = "limit_unknown"
		}
	}
	return n
}
