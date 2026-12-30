package cli

import "github.com/ScriptonBasestar/dva/internal/cirun"

// queuePressure is a workload description, never a reuse or replacement key.
// Report counts only: no local paths, refs, tokens or session identifiers.
type queuePressure struct {
	PurposeAudit       purposeAudit `json:"purpose_audit"`
	Scopes             int          `json:"scopes"`
	DistinctHeads      int          `json:"distinct_heads_within_scopes"`
	MultiHeadScopes    int          `json:"multi_head_scopes"`
	SameHeadAdditional int          `json:"additional_same_head_requests"`
	MissingIdentity    int          `json:"missing_identity"`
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
		result.PurposeAudit.observe(r)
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

// Origin is advisory. A submitter can act on a user's behalf. Never infer
// intent from an agent runtime or from an observation of a later join.
type purposeAudit struct {
	RequiredViaAgent           int `json:"required_via_agent"`
	MissingReference           int `json:"agent_protected_missing_reference"`
	NonExplicit                int `json:"agent_protected_non_explicit"`
	MissingOrigin              int `json:"missing_origin"`
	PurposeMismatch            int `json:"purpose_mismatch"`
	UserViaAgent               int `json:"user_via_agent"`
	UserViaAgentUnknownTrigger int `json:"user_via_agent_unknown_trigger"`
}

func (a *purposeAudit) observe(r *cirun.QueueRequestRecord) {
	source := firstQueueSubmitter(*r)
	if source == nil {
		a.MissingOrigin++
		return
	}
	if source.QueuePurpose != r.QueuePurpose {
		a.PurposeMismatch++
		return
	}
	if source.Kind != "ai_agent" || (r.QueuePurpose != "user" && r.QueuePurpose != "required") {
		return
	}
	if source.PurposeReference == "" {
		a.MissingReference++
	}
	if source.PurposeSource != "explicit" {
		a.NonExplicit++
	}
	if r.QueuePurpose == "required" {
		a.RequiredViaAgent++
	} else {
		a.UserViaAgent++
		if source.Trigger == "" || source.Trigger == "unknown" {
			a.UserViaAgentUnknownTrigger++
		}
	}
}
