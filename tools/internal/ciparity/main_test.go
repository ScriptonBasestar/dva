package ciparity

import (
	"os"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestRepositoryDocsStepsUseCommonTarget(t *testing.T) {
	data, err := os.ReadFile("../../../dva.yml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.ValidateConfigBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateDocsSteps(cfg); err != nil {
		t.Fatal(err)
	}

	audit := cfg.CI.Profiles["audit"]
	for i := range audit.Steps {
		if audit.Steps[i].Name == "docs" {
			audit.Steps[i].Run = "go run ./tools/doccheck"
		}
	}
	cfg.CI.Profiles["audit"] = audit
	if err := validateDocsSteps(cfg); err == nil || !strings.Contains(err.Error(), `"audit"`) {
		t.Fatalf("expected audit's independent commands to be rejected, got %v", err)
	}
}
