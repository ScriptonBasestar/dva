package cimetrics

import (
	"cmp"
	"slices"
)

// slowCompleted selects only retained observations in unfinished packages.
// Parent and child timings can overlap, so never sum them.
func slowCompleted(s Snapshot) []Progress {
	packages := make(map[string]bool)
	for _, e := range s.Incomplete {
		packages[e.Package] = true
	}
	var sample []Progress
	for _, e := range s.Completed {
		if packages[e.Package] && e.Test != "" && e.ElapsedSeconds != nil && e.Action != "skip" {
			sample = append(sample, e)
		}
	}
	slices.SortFunc(sample, func(a, b Progress) int {
		return cmp.Or(cmp.Compare(elapsedRank(b), elapsedRank(a)), cmp.Compare(a.Package, b.Package), cmp.Compare(a.Test, b.Test))
	})
	return sample[:min(5, len(sample))]
}

// diagnosticSnapshot uses only this run's completed source scan. Never wait
// again, re-read the checkout or change the stored events or retry evidence.
func (names *testNames) diagnosticSnapshot(p *Parser, s Snapshot) Snapshot {
	s.Completed = slowCompleted(s)
	if names == nil || p.noRandom || len(s.Incomplete) == 0 {
		return s
	}
	select {
	case <-names.ready:
		if names.err != nil || names.allowed == nil {
			return s
		}
	default:
		return s
	}

	// Match only static names in their own package. A subtest's opaque
	// identity covers its entire name and cannot match a top-level name.
	events := slices.Concat(s.Incomplete, s.Completed)
	s.Incomplete, s.Completed = events[:len(s.Incomplete)], events[len(s.Incomplete):]
	byPackage := make(map[string][]int)
	for i, event := range events {
		byPackage[event.Package] = append(byPackage[event.Package], i)
	}
	verified := &Parser{key: p.key, allowed: names.allowed}
	for pkg, tests := range names.allowed {
		if safe, _ := verified.labels(pkg, ""); safe != pkg {
			continue
		}
		indices := byPackage[p.opaque(pkg)]
		if len(indices) == 0 {
			continue
		}
		byTest := make(map[string][]int)
		for _, i := range indices {
			event := &events[i]
			event.Package = pkg
			if event.Test != "" {
				byTest[event.Test] = append(byTest[event.Test], i)
			}
		}
		for test := range tests {
			if _, safe := verified.labels(pkg, test); safe == test {
				for _, i := range byTest[p.opaque(test)] {
					events[i].Test = test
				}
			}
		}
	}
	return s
}
