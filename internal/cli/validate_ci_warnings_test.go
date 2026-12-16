package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestCIEntrypointWarningsAreAdvisoryAndDoNotExposeCommands(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"dva.yml":      "version: '0.5.0'\ninteraction:\n  full-ci:\n    command: 'secret-command'\n  dev-check:\n    command: 'secret-command'\n  dev-tools-check:\n    command: 'secret-command'\n  safe-test:\n    command: 'dva ci dev'\n",
		"Makefile":     "test: ## test\n\t@secret-command\ncheck: ## check\n\t@secret-command\nci: ## ci\n\t@dva ci full\ninclude more.mk\n",
		"more.mk":      "check-test: ## test\n\t@secret-command\n",
		"package.json": `{"scripts":{"test":"secret-command","dev-check":"secret-command","ci":"dva ci full"}}`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	warnings := detectCIEntrypointWarnings(cfg)
	joined := strings.Join(warnings, "\n")
	for _, expected := range []string{"Source: Makefile\nName: test", "Source: Makefile\nName: check", "Source: Makefile\nName: check-test", "Source: package.json\nName: test", "Source: package.json\nName: dev-check", "Source: interaction\nName: full-ci", "Source: interaction\nName: dev-check", "Source: interaction\nName: dev-tools-check"} {
		if !strings.Contains(joined, expected) {
			t.Errorf("missing %q in %q", expected, joined)
		}
	}
	for _, forbidden := range []string{"secret-command", "Name: ci", "Name: safe-test"} {
		if strings.Contains(joined, forbidden) {
			t.Errorf("unexpected %q in %q", forbidden, joined)
		}
	}
	for _, warning := range detectConfigSuggestionWarnings(cfg) {
		if strings.Contains(warning, `defines "test"`) || strings.Contains(warning, `defines "check"`) {
			t.Errorf("CI target suggested as interaction: %s", warning)
		}
	}
}

func TestCIEntrypointWarningsRecognizeStandardContractWithoutProfiles(t *testing.T) {
	dir := t.TempDir()
	manifest := `ci:
  contract: standard
  checks:
    lint: {run: make lint}
  dev: {steps: [{uses: lint}]}
  commit: {steps: [{uses: lint}]}
  integrate: {steps: [{uses: lint}]}
  full: {steps: [{uses: lint}]}
interaction:
  unit-tests:
    command: private-test-command
`
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	warnings := strings.Join(detectCIEntrypointWarnings(cfg), "\n")
	if !strings.Contains(warnings, "Source: interaction\nName: unit-tests") || strings.Contains(warnings, "private-test-command") {
		t.Fatalf("standard CI candidate warning = %q", warnings)
	}
}
