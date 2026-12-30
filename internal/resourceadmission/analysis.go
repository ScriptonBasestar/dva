package resourceadmission

import (
	"sort"
	"time"
)

// CompilerObservation is a lower bound from real Go tool processes in
// the command group. It does not infer an environment from a process name.
type CompilerObservation struct {
	Origin
	Step         string `json:"step"`
	SuppliedJobs int    `json:"supplied_jobs,omitempty"`
	Limit        int    `json:"worker_limit"`
	Peak         int    `json:"peak_compilers"`
	Samples      int    `json:"compiler_samples"`
	AboveBudget  bool   `json:"above_budget"`
}

type StepExcess struct {
	Origin
	Step             string `json:"step"`
	Burst            int    `json:"burst"`
	Sustained        int    `json:"sustained"`
	Unknown          int    `json:"unknown"`
	CompilerMismatch int    `json:"compiler_mismatch"`
}

func addStep(rows *[]StepExcess, delta StepExcess, capacity int) bool {
	for i := range *rows {
		r := &(*rows)[i]
		same := r.Origin == delta.Origin
		if r.RepositoryID != "" && r.RepositoryID == delta.RepositoryID && r.Profile == delta.Profile && r.Route == delta.Route && r.Actor == delta.Actor {
			same = true
			if r.Repository != delta.Repository {
				r.Repository = ""
			}
		}
		if same && r.Step == delta.Step {
			r.Burst += delta.Burst
			r.Sustained += delta.Sustained
			r.Unknown += delta.Unknown
			r.CompilerMismatch += delta.CompilerMismatch
			return true
		}
	}
	if len(*rows) >= capacity {
		return false
	}
	*rows = append(*rows, delta)
	return true
}

func (o *leaseObservation) recordStep(origin Origin, step, kind string, limit int, s intervalStats) {
	row := StepExcess{Origin: origin, Step: step}
	switch kind {
	case "burst":
		row.Burst++
	case "sustained":
		row.Sustained++
	case "unknown":
		row.Unknown++
	}
	if s.compilers > 0 {
		above := (limit > 0 && s.compilers > limit) || (s.supplied > 0 && s.compilers > s.supplied)
		if above {
			row.CompilerMismatch++
		}
		if len(o.compilers) < 16 {
			o.compilers = append(o.compilers, CompilerObservation{Origin: origin, Step: step, SuppliedJobs: s.supplied, Limit: limit, Peak: s.compilers, Samples: s.compilerSamples, AboveBudget: above})
		} else {
			o.omittedCompilers++
		}
	}
	if (kind != "" || row.CompilerMismatch > 0) && !addStep(&o.steps, row, 128) {
		o.omittedSteps++
	}
	for at, value := range s.points {
		if o.points == nil {
			o.points = map[int64]float64{}
		}
		o.points[at] += value
	}
}

// Each value is an interval average spanning the SAME UTC five-second
// boundary. Missing measurements stay distinct from measured zero CPU.
type CorePoint struct {
	Queue       *float64 `json:"queue,omitempty"`
	Interactive *float64 `json:"interactive,omitempty"`
}

func (u *HourUsage) addPoint(at int64, queue bool, cores float64) {
	if u.Points == nil {
		u.Points = map[int64]CorePoint{}
	}
	p := u.Points[at]
	v := &p.Interactive
	if queue {
		v = &p.Queue
	}
	if *v == nil {
		*v = new(float64)
	}
	**v += cores
	u.Points[at] = p
}

func (u *HourUsage) summarize() {
	u.OverlapSamples = 0
	u.PeakCombined = 0
	for _, p := range u.Points {
		if p.Interactive != nil && p.Queue != nil {
			u.OverlapSamples++
			u.PeakCombined = max(u.PeakCombined, *p.Interactive+*p.Queue)
		}
	}
}

type FollowUp struct {
	At        time.Time `json:"at"`
	Idle      int       `json:"idle_percent"`
	LoadDelta float64   `json:"load5_delta"`
	Rebounded bool      `json:"rebounded"`
}

// Join by wall time on read, including the following UTC hour. Never
// extrapolate a missing, stale, or invalid sample.
func followUps(hours []Hour) {
	var points []*IdleSample
	for _, h := range hours {
		if h.Usage != nil {
			h.Usage.summarize()
		}
		if h.Drain != nil {
			for i := range h.Drain.Samples {
				points = append(points, &h.Drain.Samples[i])
			}
		}
	}
	sort.Slice(points, func(i, j int) bool { return points[i].At.Before(points[j].At) })
	for i, p := range points {
		if p.Shadow != "would_start" {
			continue
		}
		find := func(delay time.Duration) *FollowUp {
			target := p.At.Add(delay)
			for _, q := range points[i+1:] {
				if q.At.Before(target.Add(-2 * time.Second)) {
					continue
				}
				if q.At.After(target.Add(2*time.Second)) || q.Current == "unknown" {
					return nil
				}
				return &FollowUp{At: q.At, Idle: q.Idle, LoadDelta: q.Load - p.Load, Rebounded: q.Idle < 40}
			}
			return nil
		}
		p.After30 = find(30 * time.Second)
		p.After60 = find(time.Minute)
	}
}
