package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestStandardCIEntrypointsExpandReusableChecks(t *testing.T) {
	steps := []CIStep{{Uses: "lint"}}
	cfg := &Config{CI: &CIConfig{
		Contract:  StandardCIContract,
		Checks:    map[string]CIStep{"lint": {Run: "make lint"}},
		Dev:       &CIProfile{Steps: steps},
		Commit:    &CIProfile{Steps: []CIStep{{Name: "format", Run: "make format-check"}, {Uses: "lint", DependsOn: []string{"format"}}}},
		Integrate: &CIProfile{Steps: steps},
		Full:      &CIProfile{Steps: steps},
		Profiles:  map[string]CIProfile{"quick": {Kind: "test", Steps: steps}},
	}}
	if err := cfg.validateCIProfiles(); err != nil {
		t.Fatalf("validateCIProfiles() error: %v", err)
	}
	profile, err := cfg.ResolveCIProfile("commit")
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Steps) != 2 || profile.Steps[1].Name != "lint" || profile.Steps[1].Run != "make lint" || !slices.Equal(profile.Steps[1].DependsOn, []string{"format"}) {
		t.Fatalf("expanded commit steps = %#v", profile.Steps)
	}
	optional, err := cfg.ResolveCIProfile("quick")
	if err != nil || len(optional.Steps) != 1 || optional.Steps[0].Name != "lint" {
		t.Fatalf("expanded optional profile = %#v, error %v", optional, err)
	}
}

func TestStandardCIFieldsMergeAcrossModules(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, DotDirName), 0700); err != nil {
		t.Fatal(err)
	}
	root := `modules: [ci]
ci:
  contract: standard
  checks:
    lint: {run: make lint}
  dev: {steps: [{name: root, run: "true"}]}
  commit: {steps: [{uses: lint}]}
  integrate: {steps: [{uses: lint}]}
  full: {steps: [{uses: lint}]}
`
	module := `ci:
  checks:
    lint: {run: make lint-module}
  dev: {steps: [{uses: lint}]}
`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(root), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, DotDirName, "ci.yml"), []byte(module), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := cfg.ResolveCIProfile("dev")
	if err != nil || len(profile.Steps) != 1 || profile.Steps[0].Name != "lint" || profile.Steps[0].Run != "make lint-module" {
		t.Fatalf("merged dev profile = %#v, error %v", profile, err)
	}
}

func TestStandardCIContractRejectsInvalidDeclarations(t *testing.T) {
	valid := func() *Config {
		return &Config{CI: &CIConfig{
			Contract:  StandardCIContract,
			Checks:    map[string]CIStep{"lint": {Run: "make lint"}},
			Dev:       &CIProfile{Steps: []CIStep{{Uses: "lint"}}},
			Commit:    &CIProfile{Steps: []CIStep{{Uses: "lint"}}},
			Integrate: &CIProfile{Steps: []CIStep{{Uses: "lint"}}},
			Full:      &CIProfile{Steps: []CIStep{{Uses: "lint"}}},
		}}
	}
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"missing contract", func(c *Config) { c.CI.Contract = "" }, "ci.contract: standard is required"},
		{"missing entrypoint", func(c *Config) { c.CI.Full = nil }, "ci.full is required"},
		{"empty entrypoint", func(c *Config) { c.CI.Dev.Steps = nil }, "steps must not be empty"},
		{"profile collision", func(c *Config) {
			c.CI.Profiles = map[string]CIProfile{"dev": {Kind: "test", Steps: []CIStep{{Name: "run", Run: "true"}}}}
		}, "conflicts with required"},
		{"undefined check", func(c *Config) { c.CI.Commit.Steps[0].Uses = "missing" }, "undefined ci.checks.missing"},
		{"check override", func(c *Config) { c.CI.Dev.Steps[0].Run = "make lint" }, "cannot override check fields"},
		{"nested check", func(c *Config) { c.CI.Checks["lint"] = CIStep{Uses: "other"} }, "must be one step"},
		{"duplicate expansion", func(c *Config) { c.CI.Dev.Steps = []CIStep{{Uses: "lint"}, {Uses: "lint"}} }, "duplicate step name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid()
			tc.mutate(cfg)
			err := cfg.validateCIProfiles()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("validateCIProfiles() error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestStandardCINameSuggestionsAndUnusedChecks(t *testing.T) {
	cfg := &Config{CI: &CIConfig{
		Contract: StandardCIContract,
		Checks: map[string]CIStep{
			"unittest":   {Run: "make test"},
			"int-test":   {Run: "make integration"},
			"type-check": {Run: "make types"},
			"spare":      {Run: "make spare"},
		},
		Dev:       &CIProfile{Steps: []CIStep{{Uses: "unittest"}, {Uses: "int-test"}}},
		Commit:    &CIProfile{Steps: []CIStep{{Uses: "unittest"}}},
		Integrate: &CIProfile{Steps: []CIStep{{Uses: "unittest"}}},
		Full:      &CIProfile{Steps: []CIStep{{Uses: "unittest"}}},
	}}
	warnings := strings.Join(cfg.warnCIStandard(), "\n")
	for _, want := range []string{`"unittest" is nonstandard; consider "unit"`, `"int-test" is nonstandard; consider "integration"`, `"type-check" is nonstandard; consider "typecheck"`, "ci.checks.spare is unused"} {
		if !strings.Contains(warnings, want) {
			t.Errorf("warnings lack %q:\n%s", want, warnings)
		}
	}
}

func TestEmbeddedStandardCIConformance(t *testing.T) {
	var contract struct {
		Contract    string                 `json:"contract"`
		Required    []string               `json:"required"`
		Entrypoints []StandardCIEntrypoint `json:"entrypoints"`
		Suggestions map[string]string      `json:"suggestions"`
	}
	if err := json.Unmarshal(StandardCIContractDefinition(), &contract); err != nil {
		t.Fatal(err)
	}
	if contract.Contract != StandardCIContract || !slices.Equal(contract.Required, StandardCIEntrypointNames()) || StandardCIContractRevision != "e0dae66f418d762b826f332ea1b2ee8048139eab" {
		t.Fatalf("embedded standard contract does not match pinned revision: %#v, rev %s", contract, StandardCIContractRevision)
	}
	if !reflect.DeepEqual(contract.Entrypoints, StandardCIEntrypoints()) || len(contract.Entrypoints) != 4 {
		t.Fatalf("entrypoint metadata does not match pinned definition: %#v", contract.Entrypoints)
	}
	for _, entrypoint := range contract.Entrypoints {
		if entrypoint.Name == "" || entrypoint.Purpose == "" || entrypoint.Description == "" || entrypoint.AutomaticallyIncludes == nil {
			t.Errorf("entrypoint metadata is incomplete: %#v", entrypoint)
		}
	}
	for alias, canonical := range map[string]string{"unittest": "unit", "int-test": "integration", "end-to-end": "e2e", "type-check": "typecheck"} {
		if contract.Suggestions[alias] != canonical {
			t.Errorf("suggestion %q = %q, want %q", alias, contract.Suggestions[alias], canonical)
		}
	}
}

func TestEmbeddedStandardCIContractDigest(t *testing.T) {
	digest := sha256.Sum256(standardCIContractJSON)
	if got := hex.EncodeToString(digest[:]); got != "33982a4d867352172781eb4e6a9196cd42116bb890b587c7adae70a15d07d366" {
		t.Fatalf("embedded ci-standard.json SHA-256 = %s, want pinned digest", got)
	}
}
