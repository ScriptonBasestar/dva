package cirun

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

type shadowTick struct {
	At     time.Time                      `json:"at"`
	Gate   string                         `json:"host_gate"`
	Load   float64                        `json:"load5"`
	Window *resourceadmission.DrainWindow `json:"decision,omitempty"`
}

type shadowCoverage struct {
	Decisions   int  `json:"decision_matches"`
	Legacy      int  `json:"idle_matches"`
	Missing     int  `json:"unmatched"`
	Unavailable bool `json:"unavailable,omitempty"`
	Recorded    int  `json:"recorded_decisions"`
	Held        int  `json:"held_decisions"`
}

func attachShadowWindows(ctx context.Context, dir string, jobs []*shadowJob) shadowCoverage {
	if len(jobs) == 0 {
		return shadowCoverage{}
	}
	hours, err := resourceadmission.Observations(ctx, dir, time.Now())
	if err != nil {
		return shadowCoverage{Missing: len(jobs), Unavailable: true}
	}
	return matchShadowWindows(hours, jobs)
}

func matchShadowWindows(hours []resourceadmission.Hour, jobs []*shadowJob) shadowCoverage {
	var decisions, idle []shadowTick
	var c shadowCoverage
	for _, h := range hours {
		if h.Drain == nil {
			continue
		}
		for i := range h.Drain.Windows {
			w := &h.Drain.Windows[i]
			gate := "start"
			if !w.Start {
				gate = "hold"
				c.Held++
			}
			decisions = append(decisions, shadowTick{w.At, gate, w.Load, w})
		}
		for _, p := range h.Drain.Samples {
			if p.Current == "start" || p.Current == "load" || p.Current == "hold" {
				idle = append(idle, shadowTick{p.At, p.Current, p.Load, nil})
			}
		}
	}
	c.Recorded = len(decisions)
	for _, list := range [][]shadowTick{decisions, idle} {
		slices.SortStableFunc(list, func(a, b shadowTick) int { return a.At.Compare(b.At) })
	}
	prior := func(list []shadowTick, t time.Time) *shadowTick {
		i := sort.Search(len(list), func(i int) bool { return list[i].At.After(t) })
		if i == 0 || t.Sub(list[i-1].At) > 30*time.Second {
			return nil
		}
		return &list[i-1]
	}
	for _, j := range jobs {
		if w := prior(decisions, j.start); w != nil {
			j.row.Window = w
			c.Decisions++
		} else if w := prior(idle, j.start); w != nil {
			j.row.Window = w
			c.Legacy++
		} else {
			c.Missing++
		}
	}
	return c
}

// Only veto speculative starts. Missing observations keep the claim-tick baseline.
func (t *shadowTick) blocks(now time.Time, j *shadowJob) bool {
	if t == nil {
		return false
	}
	if t.Gate != "start" {
		return true
	}
	w := t.Window
	if w == nil || j.row.SubmittedClass == "light" {
		return false
	}
	if w.Mode == modeFocus && !w.FocusHeavy {
		return true
	}
	if w.Mode == modeLoad || w.FocusHeavy {
		if w.CPUs < 1 || w.Load/float64(w.CPUs) >= w.HeavyLimit {
			return true
		}
	}
	if w.FocusHeavy {
		return false
	}
	limit, err := (&Schedule{grace: w.Grace}).EffectiveLimit(j.bounds)
	return err != nil || now.Add(limit).After(w.NextFocus)
}
