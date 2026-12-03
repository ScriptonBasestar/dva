package config

import (
	"strings"
	"testing"
)

func TestCIStageExactSelectionAndFailures(t *testing.T) {
	cfg := &Config{CI: &CIConfig{
		Profiles: map[string]CIProfile{"gate": {Timeout: "2m", Steps: []CIStep{{Name: "check", Run: "true"}}}},
		Stages:   []CIStageBinding{{Event: "merge", Target: "develop", Stage: "integrate", Profile: "gate"}},
	}}
	binding, err := cfg.ResolveCIStage("merge", "develop")
	if err != nil || binding.Profile != "gate" || binding.Stage != "integrate" {
		t.Fatalf("binding=%+v err=%v", binding, err)
	}
	if _, err := cfg.ResolveCIStage("merge", "master"); err == nil {
		t.Fatal("an undeclared target must fail")
	}
	cfg.CI.Stages = append(cfg.CI.Stages, CIStageBinding{Event: "merge", Target: "develop", Stage: "promote", Profile: "gate"})
	if _, err := cfg.ResolveCIStage("merge", "develop"); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("ambiguous mapping must fail: %v", err)
	}
}

func TestCIStageInvalidDeclarationsAndMerge(t *testing.T) {
	for _, binding := range []CIStageBinding{
		{Event: "commit", Target: "develop", Stage: "commit", Profile: "gate"},
		{Event: "merge", Target: "develop", Stage: "deploy", Profile: "gate"},
		{Event: "merge", Target: "", Stage: "integrate", Profile: "gate"},
		{Event: "deploy", Target: "prod", Stage: "deploy", Profile: "missing"},
	} {
		cfg := &Config{CI: &CIConfig{Profiles: map[string]CIProfile{"gate": {}}, Stages: []CIStageBinding{binding}}}
		if err := cfg.validateCIStages(); err == nil {
			t.Fatalf("invalid binding accepted: %+v", binding)
		}
	}
	cfg := &Config{CI: &CIConfig{Stages: []CIStageBinding{{Event: "commit"}}}}
	if err := cfg.mergeFrom(&Config{CI: &CIConfig{Stages: []CIStageBinding{}}}); err != nil {
		t.Fatal(err)
	}
	if cfg.CI.Stages == nil || len(cfg.CI.Stages) != 0 {
		t.Fatal("explicit empty overlay must clear stage mappings")
	}
}

func TestCIStageYAMLDeclaration(t *testing.T) {
	valid := `version: "0.6.0"
ci:
  stages:
    - {event: merge, target: develop, stage: integrate, profile: gate}
  profiles:
    gate:
      timeout: 2m
      steps: [{name: check, run: "true"}]
`
	if err := loadCIConfig(t, valid); err != nil {
		t.Fatal(err)
	}
	if err := loadCIConfig(t, strings.Replace(valid, "stage: integrate", "stage: deploy", 1)); err == nil {
		t.Fatal("invalid event and stage accepted")
	}
}

func TestCIProjectWarningCannotExceedEndToEndTimeout(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := &Config{CI: &CIConfig{Profiles: map[string]CIProfile{
		"gate": {Timeout: "2m", EndToEndTimeout: "1m", WarnAfter: "90s", Steps: []CIStep{{Name: "check", Run: "true"}}},
	}}}
	if _, err := cfg.ResolveCIProfile("gate"); err == nil || !strings.Contains(err.Error(), "end_to_end_timeout") {
		t.Fatalf("warning beyond overall limit must be rejected: %v", err)
	}
}
