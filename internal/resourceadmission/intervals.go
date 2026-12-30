package resourceadmission

import (
	"os/exec"
	"strings"
	"time"
)

type processKey struct {
	pid   int
	birth uint64
}

type intervalStats struct {
	leader                               int
	marks                                []time.Time
	dropped                              int
	workerSince                          time.Time
	node                                 NodeObservation
	workerDir                            string
	points                               map[int64]float64
	compilers, compilerSamples, supplied int
	previous                             map[processKey]float64
	at                                   time.Time
	streak, longest                      time.Duration
	peak                                 float64
	samples                              int
}

// Count only CPU deltas of the same live processes in adjacent samples.
// Never charge a newly discovered process's accumulated time to one tick.
func (s *intervalStats) add(now time.Time, current map[processKey]float64, limit int) {
	prev, gap := s.previous, now.Sub(s.at)
	s.previous, s.at = current, now
	if gap < 400*time.Millisecond || gap > 650*time.Millisecond || len(prev) == 0 || len(prev) != len(current) {
		s.streak = 0
		return
	}
	cpu := 0.0
	for id, v := range current {
		old, ok := prev[id]
		if !ok || v < old {
			s.streak = 0
			return
		}
		cpu += v - old
	}
	cores := cpu / gap.Seconds()
	s.samples++
	boundary := now.Truncate(5 * time.Second)
	if boundary.After(now.Add(-gap)) {
		if s.points == nil {
			s.points = map[int64]float64{}
		}
		s.points[boundary.Unix()] = cores
	}
	s.peak = max(s.peak, cores)
	if limit < 1 || cores <= float64(limit) {
		s.streak = 0
		return
	}
	s.streak += gap
	if s.streak >= 2*time.Second && s.streak-gap < 2*time.Second {
		s.mark(now)
	}
	s.longest = max(s.streak, s.longest)
}

// WaitCommand samples only the dedicated group of this launched child.
// The OS wait result remains the sole source for total CPU.
func (l *Lease) WaitCommand(cmd *exec.Cmd, started time.Time, origin Origin, limit int, step string, probe ...NodeProbe) error {
	if l == nil {
		return cmd.Wait()
	}
	if cap := l.observation.claim.WorkerLimit; limit < 1 || (cap > 0 && cap < limit) {
		limit = cap
	}
	var stats intervalStats
	nodeLimit := limit
	if len(probe) > 0 {
		p := probe[0]
		if p.Limit > 0 && (nodeLimit < 1 || p.Limit < nodeLimit) {
			nodeLimit = p.Limit
		}
		stats.workerDir = p.Directory
		stats.node.Runner = p.Runner
	}
	stats.node.Limit = nodeLimit
	var stop, done chan struct{}
	if intervalSupported && cmd.Process != nil {
		for _, v := range cmd.Env {
			if flags, ok := strings.CutPrefix(v, "GOFLAGS="); ok {
				_, stats.supplied = GoFlags(flags, 0)
			}
		}
		pgid := cmd.Process.Pid
		stats.leader = pgid
		stop, done = make(chan struct{}), make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(500 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				default:
				}
				var nodes []processKey
				values, compilers := groupCPU(pgid, &nodes)
				if compilers > 0 {
					stats.compilers = max(stats.compilers, compilers)
					stats.compilerSamples++
				}
				now := time.Now()
				stats.sampleNodes(now, values, nodes, nodeLimit)
				stats.add(now, values, limit)
				select {
				case <-stop:
					return
				case <-ticker.C:
				}
			}
		}()
	}
	err := cmd.Wait()
	elapsed := time.Since(started)
	if stop != nil {
		close(stop)
		<-done
	}
	if state := cmd.ProcessState; state != nil {
		l.recordCommand(state.UserTime()+state.SystemTime(), elapsed, origin, limit, step, stats)
	}
	return err
}
