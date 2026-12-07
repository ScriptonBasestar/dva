package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestCIPlanDoesNotLoadEnvironmentOrExecuteCommands(t *testing.T) {
	dir := t.TempDir()
	manifest := `env_file: [missing.env]
ci:
  profiles:
    commit:
      steps:
        - name: check
          run: touch executed
          environment:
            TOKEN: confidential
          condition:
            run: touch condition-executed
            timeout: 1s
`
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir, config.ForCI())
	if err != nil {
		t.Fatal(err)
	}
	withEnvPolicyGlobals(t, c, true)
	t.Setenv(ciSupervisorEnv, "invalid-for-execution")
	oldPlan, oldLookup, oldProject, oldSubproject, oldFresh := ciPlan, ciLookup, ciProject, ciSubproject, ciFresh
	t.Cleanup(func() {
		ciPlan, ciLookup, ciProject, ciSubproject, ciFresh = oldPlan, oldLookup, oldProject, oldSubproject, oldFresh
	})
	ciPlan, ciLookup, ciProject, ciSubproject, ciFresh = true, false, "", "", false
	var runErr error
	data := captureStdout(t, func() { runErr = ciCmd.RunE(ciCmd, nil) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	var plan struct {
		Schema     string           `json:"schema"`
		BudgetKind ciPlanBudgetKind `json:"budget_kind"`
		Profile    config.CIProfile `json:"profile"`
	}
	if err := json.Unmarshal([]byte(data), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Schema != "dva-ci-plan/1" || len(plan.Profile.Steps) != 1 || plan.Profile.Steps[0].Environment["TOKEN"] != "[redacted]" || strings.Contains(data, "confidential") {
		t.Fatalf("unexpected plan %s", data)
	}
	var raw struct {
		BudgetKind map[string]any `json:"budget_kind"`
	}
	if err := json.Unmarshal([]byte(data), &raw); err != nil {
		t.Fatal(err)
	}
	_, hasKind := raw.BudgetKind["kind"]
	_, hasSource := raw.BudgetKind["source"]
	if plan.BudgetKind != (ciPlanBudgetKind{}) || !hasKind || !hasSource {
		t.Fatalf("commit has no budget kind, plan %s", data)
	}
	for _, name := range []string{"executed", "condition-executed"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("plan executed %s: %v", name, err)
		}
	}
}
