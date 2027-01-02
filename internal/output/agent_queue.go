package output

import (
	"path/filepath"
	"sort"
)

// agentQueue summarizes queue documents while retaining the original exit and
// error information. A caller must use the complete JSON for item-level review.
func agentQueue(doc map[string]any, limit int) (any, bool) {
	if _, failed := doc["error"]; failed {
		return nil, false
	}
	if doc["mode"] == "plan" {
		if _, candidates := doc["candidates"].([]any); candidates {
			return agentPrune(doc, limit), true
		}
	}
	if _, ok := doc["pending_age_buckets"]; ok {
		if _, pending := doc["pending"]; pending {
			return agentSummary(doc), true
		}
	}
	if rows, ok := doc["requests"].([]any); ok {
		if _, exit := doc["exit_code"]; exit {
			return agentQueueList(doc, rows, limit), true
		}
	}
	return nil, false
}

func agentPrune(doc map[string]any, limit int) map[string]any {
	out := copyAgentFields(doc, "mode", "older_than", "digest", "excluded", "reason", "detail", "exit_code")
	candidates := doc["candidates"].([]any)
	out["candidate_count"] = len(candidates)
	if len(candidates) > 0 {
		out["candidates"], out["omitted_candidates"] = boundedAgentItems(candidates, limit)
		out["full_output"] = "--json"
	}
	return out
}

func agentSummary(doc map[string]any) map[string]any {
	out := copyAgentFields(doc, "as_of", "pending", "running", "pending_retries", "queue_pressure", "pending_pressure",
		"pending_priorities", "pending_effective_priorities", "current_host_gate", "pending_history", "pending_purposes", "pending_estimated_classes", "pending_last_drain_reasons", "pending_age_buckets",
		"pending_age_samples", "pending_age_unknown", "pending_age_p50_seconds",
		"pending_age_p95_seconds", "oldest_pending_age_seconds", "retained_requested_24h",
		"retained_flow", "retained_finished_24h", "retained_24h_activity", "retained_superseded_by_final_state",
		"superseded_effective_results", "warnings", "exit_code")
	out["omitted_fields"] = []string{"pending_profiles", "pending_24h_profiles", "pending_repositories"}
	out["detail_command"] = "dva ci queue summary --json"
	return out
}

type agentQueueGroup struct {
	RepositoryID  string         `json:"repository_local_id,omitempty"`
	Repository    string         `json:"repository"`
	Top           string         `json:"top,omitempty"`
	RelPath       string         `json:"rel_path"`
	Profile       string         `json:"profile"`
	Subproject    string         `json:"subproject,omitempty"`
	Count         int            `json:"count"`
	DistinctHeads int            `json:"distinct_heads"`
	States        map[string]int `json:"states"`
	Relations     map[string]int `json:"relations,omitempty"`
	heads         map[string]bool
}

func agentQueueList(doc map[string]any, rows []any, limit int) map[string]any {
	groups := make(map[[4]string]*agentQueueGroup)
	states := make(map[string]int)
	reasons := make(map[string]int)
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		review, _ := row["review"].(map[string]any)
		repoID := agentString(review, "repository_local_id")
		top, rel, profile, subproject := agentString(row, "top"), agentString(row, "rel_path"), agentString(row, "profile"), agentString(row, "subproject")
		// Preserve the complete top path as the fallback identity when the
		// review has no repository ID. Basenames alone can collide.
		identity := repoID
		if identity == "" {
			identity = top
		}
		key := [4]string{identity, rel, profile, subproject}
		group := groups[key]
		if group == nil {
			repository := filepath.Base(top)
			if top == "" {
				repository = "unknown"
			}
			group = &agentQueueGroup{RepositoryID: repoID, Repository: repository, RelPath: rel, Profile: profile, Subproject: subproject, States: map[string]int{}, Relations: map[string]int{}, heads: map[string]bool{}}
			if repoID == "" {
				group.Top = top
			}
			groups[key] = group
		}
		group.Count++
		state := agentString(row, "state")
		group.States[state]++
		states[state]++
		if head := agentString(row, "head"); head != "" {
			group.heads[head] = true
		}
		if relation := agentString(review, "relation"); relation != "" {
			group.Relations[relation]++
		}
		if reason := agentString(row, "last_drain_group"); reason != "" {
			reasons[reason]++
		}
	}
	list := make([]*agentQueueGroup, 0, len(groups))
	for _, group := range groups {
		group.DistinctHeads = len(group.heads)
		list = append(list, group)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		if a.RepositoryID != b.RepositoryID {
			return a.RepositoryID < b.RepositoryID
		}
		if a.Repository != b.Repository {
			return a.Repository < b.Repository
		}
		if a.Top != b.Top {
			return a.Top < b.Top
		}
		if a.RelPath != b.RelPath {
			return a.RelPath < b.RelPath
		}
		if a.Profile != b.Profile {
			return a.Profile < b.Profile
		}
		return a.Subproject < b.Subproject
	})
	count := len(list)
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return map[string]any{"requests": len(rows), "states": states, "last_drain_reasons": reasons,
		"group_count": count, "groups": list, "omitted_groups": count - len(list),
		"full_output": "--json", "exit_code": doc["exit_code"]}
}

func agentString(values map[string]any, key string) string {
	value, _ := values[key].(string)
	return value
}

func copyAgentFields(doc map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(keys))
	for _, key := range keys {
		if value, ok := doc[key]; ok {
			out[key] = value
		}
	}
	return out
}

func boundedAgentItems(items []any, limit int) ([]any, int) {
	if limit <= 0 || len(items) <= limit {
		return items, 0
	}
	return items[:limit], len(items) - limit
}
