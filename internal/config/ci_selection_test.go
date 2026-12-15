package config

import "testing"

func TestResolveCIProfileExcludesSelectionSteps(t *testing.T) {
	c := Config{CI: &CIConfig{Profiles: map[string]CIProfile{"dev": {
		Steps:          []CIStep{{Name: "all", Run: "true"}},
		SelectionSteps: []CIStep{{Name: "docs", Run: "true", TargetPattern: `docs/.*`, DependsOn: []string{"all"}}},
	}}}}
	standard, err := c.ResolveCIProfile("dev")
	if err != nil || len(standard.Steps) != 1 || standard.Steps[0].Name != "all" {
		t.Fatalf("standard profile %#v: %v", standard, err)
	}
	selected, err := c.ResolveCIProfileForSelection("dev")
	if err != nil || len(selected.Steps) != 2 || !selected.Steps[1].SelectionOnly {
		t.Fatalf("selection declarations %#v: %v", selected, err)
	}
	bad := c.CI.Profiles["dev"]
	bad.Steps = []CIStep{{Name: "all", Run: "true", DependsOn: []string{"docs"}}}
	c.CI.Profiles["dev"] = bad
	if _, err := c.ResolveCIProfile("dev"); err == nil {
		t.Fatal("ordinary step accepted a selection-only prerequisite")
	}
}
