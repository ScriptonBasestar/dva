package cli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestValidateCIProfileAdvisories(t *testing.T) {
	path := writeValidateConfigForTest(t, `ci:
  profiles:
    dev: {steps: [{name: lint, run: private-command}]}
    commit: {steps: [{name: lint, run: private-command}]}
    full: {steps: [{name: lint, run: different-command}]}
`)
	plain := runValidateCommandForTest(t, path, "validate")
	if plain.err != "" || strings.Contains(plain.stdout, "[warn] ci profile:") {
		t.Fatalf("default validation: %+v", plain)
	}
	oldJSON := jsonOutput
	jsonOutput = true
	t.Cleanup(func() { jsonOutput = oldJSON })
	result := runValidateCommandForTest(t, path, "config", "validate", "--strict", "--ci-profiles")
	var report validateReport
	if result.err != "" || json.Unmarshal([]byte(result.stdout), &report) != nil || !report.Valid || strings.Contains(result.stdout+result.stderr, "private-command") {
		t.Fatalf("profile validation: %+v", result)
	}
	var profiles []string
	for _, w := range report.Warnings {
		if w.Category == "ci_profile" {
			profiles = append(profiles, w.Fields["profile"]+"/"+w.Fields["matches"])
		}
	}
	if !slices.Equal(profiles, []string{"dev/", "commit/", "commit/dev", "full/"}) {
		t.Fatalf("unexpected profile warnings: %v", profiles)
	}
}

func TestValidateHeavyDevAdvisory(t *testing.T) {
	oldJSON := jsonOutput
	jsonOutput = true
	t.Cleanup(func() { jsonOutput = oldJSON })
	for _, tc := range []struct {
		name, class string
		want        bool
	}{
		{"heavy dev", "heavy", true},
		{"light dev", "light", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeValidateConfigForTest(t, fmt.Sprintf(`ci:
  contract: standard
  dev:
    admission: {class: %s, priority: interactive, wait_timeout: 30s}
    steps: [{name: lint, run: private-command, environment: {TOKEN: private-value}}]
  commit: {steps: [{name: format, run: make format}]}
  integrate:
    admission: {class: heavy, priority: normal, wait_timeout: 1m}
    steps: [{name: affected, run: make affected}]
  full: {steps: [{name: all, run: make all}]}
`, tc.class))
			result := runValidateCommandForTest(t, path, "config", "validate", "--strict", "--ci-profiles")
			var report validateReport
			if result.err != "" || json.Unmarshal([]byte(result.stdout), &report) != nil || !report.Valid {
				t.Fatalf("strict profile validation: %+v", result)
			}
			if strings.Contains(result.stdout+result.stderr, "private-") {
				t.Fatal("profile diagnostics exposed a command or environment value")
			}
			var warned bool
			for _, warning := range report.Warnings {
				if warning.Category != "ci_profile" || !strings.Contains(warning.Message, "heavy admission") {
					continue
				}
				if warned || warning.Fields["profile"] != "dev" {
					t.Fatalf("unexpected heavy admission warning: %+v", warning)
				}
				warned = true
			}
			if warned != tc.want {
				t.Fatalf("heavy dev advisory = %t, want %t", warned, tc.want)
			}
		})
	}
}

func TestCIProfileAdvisoriesExpandStandardChecks(t *testing.T) {
	p := &config.CIProfile{Steps: []config.CIStep{{Uses: "lint"}}, Admission: &config.CIAdmission{Class: "light", Priority: "interactive", WaitTimeout: "1s"}}
	c := &config.Config{CI: &config.CIConfig{Contract: config.StandardCIContract, Checks: map[string]config.CIStep{"lint": {Run: "make lint"}}, Dev: p, Commit: p, Integrate: p, Full: p}}
	warnings := detectCIProfileWarnings(c)
	if len(warnings) != 3 {
		t.Fatalf("warnings: %v", warnings)
	}
	for _, w := range warnings {
		if !strings.HasSuffix(w, "Matches: dev") {
			t.Fatalf("unexpected advisory: %s", w)
		}
	}
}

func TestLegacyHeavyDevHasNoStandardAdvisory(t *testing.T) {
	c := &config.Config{CI: &config.CIConfig{Profiles: map[string]config.CIProfile{
		"dev": {
			Admission: &config.CIAdmission{Class: "heavy", Priority: "interactive", WaitTimeout: "30s"},
			Steps:     []config.CIStep{{Name: "build", Run: "make build"}},
		},
	}}}
	if warnings := detectCIProfileWarnings(c); len(warnings) != 0 {
		t.Fatalf("legacy dev advisories: %v", warnings)
	}
}
