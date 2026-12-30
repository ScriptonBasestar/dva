package cli

import (
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

// Fields are names, never expressions. The effect classifier uses the same
// grammar as the command and rejects unknown and repeated names.
const statsFieldNames = "selected,status_counts,duration_goal,verification,excluded_by_reason,read_exclusions,missing_admission,profile_unassigned_repository_id,native_stage_costs"

func validStatsFields(value string) bool {
	allowed := make(map[string]bool)
	for _, key := range strings.Split(statsFieldNames, ",") {
		allowed[key] = true
	}
	for _, key := range strings.Split(value, ",") {
		if !allowed[key] {
			return false
		}
		delete(allowed, key)
	}
	return true
}

func statsView(selection cirun.HistorySelection, goal time.Duration, fields string, summary bool, limit int) map[string]any {
	s, groups := cirun.DescribeTimingOverview(selection, goal)
	if limit < 1 {
		limit = defaultAgentRows
	}
	ranking := s.Native.Ranking
	native := map[string]any{"excluded_runs": s.Native.Excluded}
	if summary && len(ranking) > limit {
		native["omitted_ranking"] = len(ranking) - limit
		ranking = ranking[:limit]
	}
	native["ranking"] = ranking
	view := map[string]any{
		"selected": s.Selected, "status_counts": s.Status, "verification": s.Verification,
		"excluded_by_reason": s.Excluded, "read_exclusions": s.ReadExclusions,
		"missing_admission": s.MissingAdmission, "profile_unassigned_repository_id": s.ProfileUnassigned,
		"native_stage_costs": native,
	}
	if fields != "" {
		view["duration_goal"] = s.Goal
		result := map[string]any{}
		for _, key := range strings.Split(fields, ",") {
			result[key] = view[key]
		}
		return result
	}
	if s.Goal != nil {
		view["duration_goal"] = s.Goal
	}
	outcomes := map[string]int{}
	for _, a := range s.Admission {
		outcomes[a.Outcome] += a.Attempts
	}
	view["admission_counts"] = outcomes
	view["omitted"] = map[string]int{"observed_groups": groups, "admission_outcomes": len(s.Admission)}
	view["schema"] = "dva-ci-stats-summary/1"
	view["full_output"] = "--json"
	return view
}
