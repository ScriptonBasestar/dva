package output

// Limit display rows after counting every outcome. Raw observations include
// nested worker budgets and stage collections. Keep them in full output only.
func compactReceipts(doc map[string]any, limit int) {
	omitted := map[string]int{}
	for _, key := range []string{"observations", "conditions", "request_runs", "step_cache_lookups"} {
		switch v := doc[key].(type) {
		case []any:
			omitted[key] = len(v)
		case map[string]any:
			omitted[key] = len(v)
		default:
			continue
		}
		delete(doc, key)
	}
	for _, key := range []string{"runs", "current_longest_steps", "changes"} {
		rows, ok := doc[key].([]any)
		if !ok {
			continue
		}
		if key == "runs" {
			statuses := map[string]int{}
			steps := map[string]int{}
			unverified := 0
			for _, row := range rows {
				run, _ := row.(map[string]any)
				statuses[agentString(run, "status")]++
				unverified += countReceiptSteps(run, steps)
			}
			doc["status_counts"] = statuses
			doc["step_status_counts"] = steps
			doc["unverified_steps"] = unverified
		}
		visible, n := boundedAgentItems(rows, limit)
		doc[key] = visible
		if n > 0 {
			omitted[key] = n
		}
		if key != "changes" {
			for _, row := range visible {
				if run, ok := row.(map[string]any); ok {
					// A longest-step ranking already excludes short steps.
					// Only the source verification totals cover the full selection.
					if key == "current_longest_steps" {
						boundReceiptRows(run, "steps", limit)
					} else {
						compactReceipt(run, limit)
					}
				}
			}
		}
	}
	for _, key := range []string{"before", "after"} {
		if run, ok := doc[key].(map[string]any); ok {
			compactReceipt(run, limit)
		}
	}
	if doc["id"] != nil {
		compactReceipt(doc, limit)
	}
	if len(omitted) > 0 {
		doc["omitted"] = omitted
	}
	doc["full_output"] = "--json"
}

func countReceiptSteps(run map[string]any, counts map[string]int) int {
	rows, _ := run["steps"].([]any)
	unverified := 0
	for _, raw := range rows {
		step, _ := raw.(map[string]any)
		counts[agentString(step, "status")]++
		if step["unverified_exit_code"] != nil {
			unverified++
		}
	}
	return unverified
}

func compactReceipt(run map[string]any, limit int) {
	if run["observability"] != nil {
		delete(run, "observability")
		run["omitted_observability"] = true
	}
	if run["steps"] != nil {
		counts := map[string]int{}
		run["unverified_steps"] = countReceiptSteps(run, counts)
		run["step_status_counts"] = counts
	}
	for _, key := range []string{"steps", "slowest_steps", "recorded_duration_ranking"} {
		boundReceiptRows(run, key, limit)
	}
	if path, ok := run["dependency_path"].(map[string]any); ok {
		boundReceiptRows(path, "steps", limit)
	}
	if native, ok := run["native_stages"].(map[string]any); ok {
		counts := map[string]int{}
		rows, _ := native["stages"].([]any)
		for _, r := range rows {
			stage, _ := r.(map[string]any)
			counts[agentString(stage, "status")]++
		}
		native["stage_status_counts"] = counts
		boundReceiptRows(native, "stages", limit)
	}
}

func boundReceiptRows(doc map[string]any, key string, limit int) {
	if rows, ok := doc[key].([]any); ok && len(rows) > limit {
		doc[key] = rows[:limit]
		doc["display_omitted_"+key] = len(rows) - limit
	}
}
