package config

import "testing"

func TestSelectionSchemaMatchesRuntime(t *testing.T) {
	const prefix = "ci:\n  profiles:\n    dev:\n      steps: [{name: all, run: echo}]\n      selection_steps:\n        - name: lint\n          run: echo\n"
	for _, tc := range []struct {
		option string
		valid  bool
	}{
		{"", true},
		{"target_pattern: '^[a-z]+$'", true},
		{"reuse: {inputs: [go.mod], tools: [go], max_age: 5m}", true},
		{"reuse: {inputs: [go.mod]}", false},
		{"target_pattern: ''", false},
	} {
		content := prefix + "          " + tc.option + "\n"
		err := validateYAMLSchema([]byte(content))
		if (err == nil) != tc.valid {
			t.Fatalf("schema for %q: %v", tc.option, err)
		}
		if tc.valid {
			cfg := loadConfigForSchemaTest(t, t.TempDir(), content)
			if err := cfg.Validate(); err != nil {
				t.Fatalf("runtime for %q: %v", tc.option, err)
			}
		}
	}
}

func TestResolveCIProfileExcludesSelectionSteps(t *testing.T) {
	c := Config{CI: &CIConfig{Profiles: map[string]CIProfile{"dev": {
		Steps:          []CIStep{{Name: "all", Run: "true"}},
		SelectionSteps: []CIStep{{Name: "docs", Run: "true", DependsOn: []string{"all"}}},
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
