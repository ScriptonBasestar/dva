package config

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
)

// StandardCIContractJSON is the pinned, offline definition of the standard CI vocabulary.
//
//go:embed testdata/ci-standard.json
var standardCIContractJSON []byte

// StandardCIEntrypoint describes one required CI command from the pinned
// standard contract. It is metadata only; DVA does not infer execution order
// or automatic inclusion from these descriptions.
type StandardCIEntrypoint struct {
	Name                  string   `json:"name"`
	Purpose               string   `json:"purpose"`
	Description           string   `json:"description"`
	AutomaticallyIncludes []string `json:"automatically_includes" yaml:"automatically_includes"`
}

func StandardCIContractDefinition() []byte {
	return append([]byte(nil), standardCIContractJSON...)
}

func StandardCIEntrypoints() []StandardCIEntrypoint {
	var definition struct {
		Entrypoints []StandardCIEntrypoint `json:"entrypoints"`
	}
	if err := json.Unmarshal(standardCIContractJSON, &definition); err != nil {
		panic(fmt.Errorf("decode embedded standard CI contract: %w", err))
	}
	return definition.Entrypoints
}

func (c *Config) warnCIStandard() []string {
	if c == nil || c.CI == nil || c.CI.Contract != StandardCIContract {
		return nil
	}
	var definition struct {
		Suggestions map[string]string `json:"suggestions"`
	}
	if err := json.Unmarshal(standardCIContractJSON, &definition); err != nil {
		panic(fmt.Errorf("decode embedded standard CI contract: %w", err))
	}
	var warnings []string
	used := make(map[string]bool, len(c.CI.Checks))
	suggested := make(map[string]bool, len(definition.Suggestions))
	checkName := func(name string) {
		if suggestion := definition.Suggestions[name]; suggestion != "" && !suggested[name] {
			warnings = append(warnings, fmt.Sprintf("ci check or step name %q is nonstandard; consider %q", name, suggestion))
			suggested[name] = true
		}
	}
	visit := func(profile CIProfile) {
		steps := append(slices.Clone(profile.Steps), profile.SelectionSteps...)
		for _, step := range steps {
			if step.Uses != "" {
				used[step.Uses] = true
				checkName(step.Uses)
			} else {
				checkName(step.Name)
			}
		}
	}
	for _, name := range requiredCIEntrypoints {
		if profile := c.CI.entrypoint(name); profile != nil {
			visit(*profile)
		}
	}
	profileNames := make([]string, 0, len(c.CI.Profiles))
	for name := range c.CI.Profiles {
		profileNames = append(profileNames, name)
	}
	sort.Strings(profileNames)
	for _, name := range profileNames {
		visit(c.CI.Profiles[name])
	}
	checkNames := make([]string, 0, len(c.CI.Checks))
	for name := range c.CI.Checks {
		checkNames = append(checkNames, name)
	}
	sort.Strings(checkNames)
	for _, name := range checkNames {
		checkName(name)
		if !used[name] {
			warnings = append(warnings, fmt.Sprintf("ci.checks.%s is unused", name))
		}
	}
	for i, name := range checkNames {
		for _, other := range checkNames[i+1:] {
			if reflect.DeepEqual(c.CI.Checks[name], c.CI.Checks[other]) {
				warnings = append(warnings, fmt.Sprintf("ci.checks.%s duplicates ci.checks.%s", other, name))
			}
		}
	}
	return warnings
}
