package config

import (
	"maps"
	"slices"
	"testing"
)

func declaredEnvironment(c *Config) map[string]string {
	got := map[string]string{}
	c.VisitDeclaredEnvironment(func(name, value string) { got[name] = value })
	return got
}

func TestVisitDeclaredEnvironmentCoversEveryCILocation(t *testing.T) {
	step := func(name string) CIStep {
		return CIStep{
			Environment: map[string]string{name: "step"},
			OCI:         &CIOCI{Environment: map[string]string{name + "_OCI": "oci"}},
			Reuse:       &CIReuse{Environment: []string{"NAME_ONLY"}},
		}
	}
	profile := func(name string) *CIProfile {
		return &CIProfile{Steps: []CIStep{step(name)}, SelectionSteps: []CIStep{step(name + "_SELECT")}}
	}
	got := declaredEnvironment(&Config{CI: &CIConfig{
		Checks: map[string]CIStep{"lint": step("CHECK")},
		Dev:    profile("DEV"), Commit: profile("COMMIT"), Integrate: profile("INTEGRATE"), Full: profile("FULL"),
		Profiles: map[string]CIProfile{"extra": *profile("EXTRA")},
	}})
	want := map[string]string{"CHECK": "step", "CHECK_OCI": "oci"}
	for _, name := range []string{"DEV", "COMMIT", "INTEGRATE", "FULL", "EXTRA"} {
		for _, location := range []string{name, name + "_SELECT"} {
			want[location], want[location+"_OCI"] = "step", "oci"
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("visited %v\nwant %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

func TestVisitDeclaredEnvironmentCoversTheRestOfTheConfig(t *testing.T) {
	got := declaredEnvironment(&Config{
		Vars:        map[string]string{"ROOT_VAR": "1"},
		Environment: map[string]string{"ROOT_ENV": "2"},
		Interaction: map[string]*InteractionCommand{"env": {Environment: map[string]string{"COMMAND": "3"}}, "none": nil},
		Stack: map[string]*LifecycleEntry{"api": {
			Vars: map[string]string{"ENTRY": "4"},
			Runners: map[string]any{
				"native": map[string]any{"run": "serve", "env": map[string]any{"RUNNER": "5", "PORT": 6}},
				"docker": map[string]any{"env": []any{"LISTED=a=b", "NAME_ONLY"}},
			},
		}},
		Plans:   map[string]*PlanConfig{"dev": {Vars: map[string]string{"PLAN": "7"}}},
		Sites:   map[string]*SiteConfig{"lab": {Vars: map[string]string{"SITE": "8"}}},
		Compare: map[string]*CompareConfig{"pair": {Variants: map[string]string{"env": "not-a-variable"}}},
	})
	want := map[string]string{
		"ROOT_VAR": "1", "ROOT_ENV": "2", "COMMAND": "3", "ENTRY": "4", "RUNNER": "5", "PORT": "6",
		"LISTED": "a=b", "PLAN": "7", "SITE": "8",
	}
	if !maps.Equal(got, want) {
		t.Errorf("visited %v, want %v", got, want)
	}
	(*Config)(nil).VisitDeclaredEnvironment(func(string, string) { t.Error("a nil config declares nothing") })
}
