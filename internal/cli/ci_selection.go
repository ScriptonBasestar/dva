package cli

import (
	"crypto/sha256"
	"fmt"
	"regexp"

	"github.com/ScriptonBasestar/dva/internal/config"
)

type ciSelection struct {
	Step   string `json:"step"`
	Target string `json:"target,omitempty"`
}

// selectCIProfile retains the selected step and all of its prerequisites.
// Selection-only declarations are omitted from normal runs.
func selectCIProfile(name string, p config.CIProfile, stepName, target string) (config.CIProfile, *ciSelection, string, error) {
	if stepName == "" {
		if target != "" {
			return p, nil, "", fmt.Errorf("--target requires --step")
		}
		steps := make([]config.CIStep, 0, len(p.Steps))
		for _, s := range p.Steps {
			if !s.SelectionOnly {
				steps = append(steps, s)
			}
		}
		p.Steps = steps
		return p, nil, name, nil
	}
	if name != "dev" && name != "commit" {
		return p, nil, "", fmt.Errorf("--step supports only dev and commit")
	}
	steps := make(map[string]config.CIStep, len(p.Steps))
	for _, s := range p.Steps {
		steps[s.Name] = s
	}
	s, ok := steps[stepName]
	if !ok || !s.Selectable {
		return p, nil, "", fmt.Errorf("step %q is not declared selectable", stepName)
	}
	if s.TargetPattern == "" && target != "" {
		return p, nil, "", fmt.Errorf("step %q does not accept a target", stepName)
	}
	if s.TargetPattern != "" {
		if len(target) == 0 || len(target) > 1024 {
			return p, nil, "", fmt.Errorf("step %q requires a target of at most 1024 bytes", stepName)
		}
		re, err := regexp.Compile("^(?:" + s.TargetPattern + ")$")
		if err != nil || !re.MatchString(target) {
			return p, nil, "", fmt.Errorf("target does not match step %q target_pattern", stepName)
		}
	}
	needed := map[string]bool{}
	var visit func(string) error
	visit = func(n string) error {
		if needed[n] {
			return nil
		}
		dep, exists := steps[n]
		if !exists {
			return fmt.Errorf("unknown dependency %q", n)
		}
		if n != stepName && dep.SelectionOnly {
			return fmt.Errorf("selection-only dependency %q is unsupported", n)
		}
		needed[n] = true
		for _, dependency := range dep.DependsOn {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(stepName); err != nil {
		return p, nil, "", err
	}
	selected := make([]config.CIStep, 0, len(needed))
	for _, step := range p.Steps {
		if needed[step.Name] {
			if step.Reuse != nil {
				// Every selected prerequisite receives the target as well. Include it
				// in its identity without changing the reusable profile declaration.
				reuse := *step.Reuse
				reuse.Environment = append(append([]string(nil), reuse.Environment...), "DVA_CI_TARGET")
				step.Reuse = &reuse
			}
			step.SelectionOnly = false
			selected = append(selected, step)
		}
	}
	p.Steps = selected
	if name == "dev" && p.Kind == "" {
		p.Kind = "dev"
	}
	sum := sha256.Sum256([]byte(stepName + "\x00" + target))
	return p, &ciSelection{Step: stepName, Target: target}, fmt.Sprintf("%s.selection.%x", name, sum[:16]), nil
}
