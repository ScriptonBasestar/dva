package output

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
)

// SetAgentOutput applies to CLI stdout only. A zero limit restores full JSON.
// Files, receipts and child process protocols use their own encoders.
func SetAgentOutput(command string, limit int) {
	agentCommand, agentLimit = command, limit
	compactJSON = limit > 0
}

// SetCompactJSON controls whitespace independently of field selection.
func SetCompactJSON(compact bool) { compactJSON = compact }

var (
	agentCommand string
	agentLimit   int
	compactJSON  bool
)

func marshalAgent(data any, command string, limit int) ([]byte, error) {
	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, err
	}
	if doc, ok := value.(map[string]any); ok {
		if _, failed := doc["error"]; failed && doc["attestation"] == nil {
			return raw, nil
		}
		switch command {
		case "dva ci":
			if doc["schema"] == "dva-ci-plan/1" {
				compactCIPlan(doc)
				return json.Marshal(doc)
			}
			// Keep every available name. The pinned definition can be recovered by revision.
			if doc["schema"] == "dva-ci-list/1" && doc["standard_definition"] != nil {
				delete(doc, "standard_definition")
				doc["full_output"] = "--json"
			}
		case "dva ls":
			return json.Marshal(agentNames(doc, limit))
		case "dva manifest", "dva show":
			for _, field := range []string{"static_commands", "dynamic_commands", "ci_profiles", "interaction_commands", "runners", "plans"} {
				if entries, ok := doc[field].(map[string]any); ok {
					doc[field] = agentNames(entries, limit)
				}
			}
		case "dva ci queue list", "dva ci queue prune", "dva ci queue summary":
			if summary, ok := agentQueue(doc, limit); ok {
				return json.Marshal(summary)
			}
		case "dva ci history", "dva ci show", "dva ci compare":
			compactReceipts(doc, limit)
			return json.Marshal(doc)
		case "dva ci logs":
			if log, ok := doc["log"].(string); ok {
				lines := strings.SplitAfter(log, "\n")
				if lines[len(lines)-1] == "" {
					lines = lines[:len(lines)-1]
				}
				if len(lines) > limit {
					doc["omitted_lines"] = len(lines) - limit
					doc["log"] = strings.Join(lines[len(lines)-limit:], "")
					doc["full_output"] = "--json"
				}
			}
		}
	}
	return json.Marshal(agentDocument(value, limit))
}

// Keep every command, condition and dependency, even beyond the display limit.
// A step name alone cannot tell an agent whether it invokes tests.
func compactCIPlan(doc map[string]any) {
	profile, _ := doc["profile"].(map[string]any)
	dispatch, _ := doc["dispatch"].(map[string]any)
	// Dispatch can supply defaults or omit the execution budget. Only
	// collapse aliases when the complete value survives in the summary.
	dropDuplicate := func(fields map[string]any, key string, retained any) {
		if retained != nil && reflect.DeepEqual(fields[key], retained) {
			delete(fields, key)
		}
	}
	dropDuplicate(doc, "name", doc["entrypoint"])
	dropDuplicate(profile, "admission", dispatch["admission"])
	dropDuplicate(profile, "purpose", dispatch["purpose"])
	dropDuplicate(profile, "timeout", dispatch["execution_timeout"])

	for _, key := range []string{"steps", "selection_steps"} {
		steps, _ := profile[key].([]any)
		for _, item := range steps {
			step, _ := item.(map[string]any)
			delete(step, "environment")
			oci, _ := step["oci"].(map[string]any)
			delete(oci, "environment")
			for _, field := range []string{"workdir", "timeout"} {
				if step[field] == "" {
					delete(step, field)
				}
			}
			if deps, _ := step["depends_on"].([]any); len(deps) == 0 {
				delete(step, "depends_on")
			}
			// Retain scope, age and executable probes. The full declaration
			// is required to audit cache inputs or establish reuse eligibility.
			reuse, _ := step["reuse"].(map[string]any)
			for _, field := range []string{"inputs", "outputs", "tools", "environment", "unless_environment"} {
				delete(reuse, field)
			}
		}
	}
	doc["full_output"] = "--json"
}

func agentNames(entries map[string]any, limit int) map[string]any {
	names := slices.Sorted(maps.Keys(entries))
	shown := min(len(names), limit)
	return map[string]any{"names": names[:shown], "omitted": len(names) - shown, "full_output": "--json"}
}

// Never truncate diagnostics or silently drop rows. Keep the full fallback
// for unfamiliar objects and summarize only known collection fields.
func agentDocument(value any, limit int) any {
	switch doc := value.(type) {
	case []any:
		rows, omitted := boundedAgentItems(doc, limit)
		for i, item := range rows {
			rows[i] = agentReport(item)
		}
		if omitted > 0 {
			return map[string]any{"items": rows, "omitted": omitted, "full_output": "--json"}
		}
		return rows
	case map[string]any:
		if _, ok := doc["error"]; ok && doc["attestation"] == nil {
			return doc
		}
		if _, ok := doc["attestation"]; ok && doc["steps"] != nil {
			return agentReport(doc)
		}
		omitted := map[string]int{}
		for _, key := range []string{"commands", "interactions", "plans", "services", "entries", "runs", "results", "decisions", "candidates", "items", "requests", "subprojects"} {
			if items, ok := doc[key].([]any); ok {
				rows, n := boundedAgentItems(items, limit)
				for i, item := range rows {
					rows[i] = agentReport(item)
				}
				doc[key] = rows
				if n > 0 {
					omitted[key] = n
				}
			}
		}
		if len(omitted) > 0 {
			doc["omitted"] = omitted
			doc["full_output"] = "--json"
		}
	}
	return value
}

func agentReport(value any) any {
	doc, ok := value.(map[string]any)
	if !ok || doc["attestation"] == nil || doc["id"] == nil || doc["status"] == nil {
		return value
	}
	out := copyAgentFields(doc, "id", "profile", "subproject", "status", "duration", "error", "skip_reason", "log_path", "conflict", "external_deadline", "request", "queue", "tracker")
	counts := map[string]int{}
	var problems []any
	steps, _ := doc["steps"].([]any)
	for _, raw := range steps {
		step, _ := raw.(map[string]any)
		status := agentString(step, "status")
		counts[status]++
		if status != "succeeded" || step["error"] != nil {
			problems = append(problems, copyAgentFields(step, "name", "status", "error", "skip_reason", "duration", "unverified_exit_code"))
		}
	}
	out["step_counts"] = counts
	if len(problems) > 0 {
		out["steps"] = problems
	}
	out["full_output"] = "--json"
	return out
}
