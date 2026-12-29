package cli

import (
	"encoding/json"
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
