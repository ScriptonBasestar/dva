package cimetrics

import "slices"

// diagnosticSnapshot uses only this run's completed source scan. Never wait
// again, re-read the checkout or change the stored events or retry evidence.
func (names *testNames) diagnosticSnapshot(p *Parser, s Snapshot) Snapshot {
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
	s.Incomplete = slices.Clone(s.Incomplete)
	byPackage := make(map[string][]int)
	for i, event := range s.Incomplete {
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
			event := &s.Incomplete[i]
			event.Package = pkg
			if event.Test != "" {
				byTest[event.Test] = append(byTest[event.Test], i)
			}
		}
		for test := range tests {
			if _, safe := verified.labels(pkg, test); safe == test {
				for _, i := range byTest[p.opaque(test)] {
					s.Incomplete[i].Test = test
				}
			}
		}
	}
	return s
}
