package config

import (
	"fmt"
	"strings"
	"unicode"
)

// CIStageBinding associates an explicit event and target with a stage and profile.
// Targets are exact branch or environment names, never patterns or shell commands.
type CIStageBinding struct {
	Event   string `yaml:"event" json:"event"`
	Target  string `yaml:"target,omitempty" json:"target,omitempty"`
	Stage   string `yaml:"stage" json:"stage"`
	Profile string `yaml:"profile" json:"profile"`
}

func (c *Config) validateCIStages() error {
	if c == nil || c.CI == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(c.CI.Stages))
	for _, binding := range c.CI.Stages {
		valid := false
		switch binding.Event {
		case "commit":
			valid = binding.Stage == "commit" && binding.Target == ""
		case "merge":
			valid = (binding.Stage == "integrate" || binding.Stage == "promote") && validCITarget(binding.Target)
		case "rebase":
			valid = binding.Stage == "integrate" && validCITarget(binding.Target)
		case "deploy":
			valid = binding.Stage == "deploy" && validCITarget(binding.Target)
		}
		if !valid {
			return fmt.Errorf("ci stages: invalid event %q, target %q and stage %q combination", binding.Event, binding.Target, binding.Stage)
		}
		if _, ok := c.CI.Profiles[binding.Profile]; !ok {
			return fmt.Errorf("ci stages: profile %q is not defined", binding.Profile)
		}
		key := binding.Event + "\x00" + binding.Target
		if _, duplicate := seen[key]; duplicate {
			return fmt.Errorf("ci stages: duplicate mapping for event %q target %q", binding.Event, binding.Target)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func validCITarget(target string) bool {
	if target == "" || strings.TrimSpace(target) != target {
		return false
	}
	return !strings.ContainsFunc(target, unicode.IsControl)
}

// ResolveCIStage selects an exact event and target mapping. No implicit fallback
// is permitted because a missing mapping cannot establish a gate's scope.
func (c *Config) ResolveCIStage(event, target string) (CIStageBinding, error) {
	if err := c.validateCIStages(); err != nil {
		return CIStageBinding{}, err
	}
	if c != nil && c.CI != nil {
		for _, binding := range c.CI.Stages {
			if binding.Event == event && binding.Target == target {
				return binding, nil
			}
		}
	}
	return CIStageBinding{}, fmt.Errorf("ci stages: no mapping for event %q target %q", event, target)
}
