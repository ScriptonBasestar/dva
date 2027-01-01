package cirun

import (
	"cmp"
	"math"
	"slices"
	"time"
)

type durationGroup struct {
	class, profile string
	timeout        time.Duration
}

func (j *shadowJob) durationGroup() durationGroup {
	return durationGroup{j.row.SubmittedClass, j.key.profile, j.bounds.Timeout}
}

// Both histories are truncated in completion order before this request arrived.
// Failures supply a lower bound, never a discount on a successful run.
func (j *shadowJob) predictDuration(failures, peers []time.Duration) {
	j.row.SuccessOnlyMS = j.limit.Milliseconds()
	j.predicted = j.limit.Minutes()
	j.row.Failures = len(failures)
	if len(failures) > 0 {
		longest := slices.Max(failures)
		ref := j.limit
		if j.row.Samples == 0 && len(peers) >= 5 {
			sorted := slices.Clone(peers)
			slices.Sort(sorted)
			p80 := sorted[len(sorted)-1-len(sorted)/5]
			if longest <= p80 {
				ref = min(ref, p80)
			}
		}
		weight := float64(len(failures))
		for _, d := range failures {
			if d.Minutes() < ref.Minutes()/4 {
				j.row.Early++
				weight -= 0.75
			}
		}
		if j.row.Samples == 0 {
			j.predicted = (2*ref.Minutes() + weight*longest.Minutes()) / (2 + weight)
		}
		j.predicted = max(j.predicted, longest.Minutes())
	}
	j.row.PredictedMS = int64(math.Round(j.predicted * 60000))
}

func shadowScore(wait, duration float64, cost int, behind bool) float64 {
	score := 50*wait/(wait+60) + 40*math.Exp2(-duration/30) + 10*(1-float64(cost)/100)
	if behind {
		score -= 20 * duration / (duration + 20)
	}
	return score
}

type shadowChoice struct {
	job   *shadowJob
	score float64
}

// The input is in arrival/ID order. A blocked predecessor still counts when
// assessing the risk of making a newer request occupy the same repository.
func rankedShadow(jobs []*shadowJob, started map[*shadowJob]bool, now time.Time, tick *shadowTick, corrected bool) []shadowChoice {
	var choices []shadowChoice
	seen := map[string]bool{}
	for _, p := range jobs {
		age := now.Sub(p.arrival)
		if age < 5*time.Minute {
			break
		}
		if started[p] {
			continue
		}
		behind := seen[p.key.repo]
		seen[p.key.repo] = true
		if !p.row.knownClass() || tick.blocks(now, p) {
			continue
		}
		minutes := p.limit.Minutes()
		if corrected {
			minutes = p.predicted
		}
		score := shadowScore(age.Minutes(), minutes, p.row.Estimate.Points, behind)
		if score >= 55 {
			choices = append(choices, shadowChoice{p, score})
		}
	}
	slices.SortStableFunc(choices, func(a, b shadowChoice) int { return cmp.Compare(b.score, a.score) })
	return choices
}
