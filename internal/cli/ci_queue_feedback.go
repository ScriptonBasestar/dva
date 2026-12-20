package cli

import "github.com/ScriptonBasestar/dva/internal/cirun"

// queuePressure is a workload description, never a reuse or replacement key.
// Report counts only: no local paths, refs, tokens or session identifiers.
type queuePressure struct {
	Scopes             int `json:"scopes"`
	DistinctHeads      int `json:"distinct_heads_within_scopes"`
	MultiHeadScopes    int `json:"multi_head_scopes"`
	SameHeadAdditional int `json:"additional_same_head_requests"`
	MissingIdentity    int `json:"missing_identity"`
}

type feedbackScope struct {
	common, rel, profile, subproject, base string
}

func pendingPressure(records []cirun.QueueRequestRecord) queuePressure {
	var result queuePressure
	scopes := make(map[feedbackScope]map[string]struct{})
	for i := range records {
		r := &records[i]
		if r.State != cirun.RequestPending {
			continue
		}
		if r.CommonDir == "" || r.RelPath == "" || r.Profile == "" || r.Head == "" {
			result.MissingIdentity++
			continue
		}
		k := feedbackScope{r.CommonDir, r.RelPath, r.Profile, r.Subproject, r.Base}
		heads := scopes[k]
		if heads == nil {
			heads = make(map[string]struct{})
			scopes[k] = heads
			result.Scopes++
		}
		if _, ok := heads[r.Head]; ok {
			result.SameHeadAdditional++
			continue
		}
		heads[r.Head] = struct{}{}
		result.DistinctHeads++
		if len(heads) == 2 {
			result.MultiHeadScopes++
		}
	}
	return result
}
