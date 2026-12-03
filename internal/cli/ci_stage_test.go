package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestCIStagePlanSelection(t *testing.T) {
	dir := t.TempDir()
	manifest := `version: "0.6.0"
ci:
  stages:
    - {event: merge, target: develop, stage: integrate, profile: gate}
  profiles:
    gate:
      timeout: 2m
      steps: [{name: check, run: "true"}]
`
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir, config.ForCI())
	if err != nil {
		t.Fatal(err)
	}
	withEnvPolicyGlobals(t, c, true)
	oldPlan, oldEvent, oldTarget := ciPlan, ciEvent, ciTarget
	t.Cleanup(func() { ciPlan, ciEvent, ciTarget = oldPlan, oldEvent, oldTarget })
	ciPlan, ciEvent, ciTarget = true, "merge", "develop"
	var runErr error
	data := captureStdout(t, func() { runErr = ciCmd.RunE(ciCmd, nil) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	var plan struct {
		Name      string                `json:"name"`
		Selection config.CIStageBinding `json:"selection"`
	}
	if err := json.Unmarshal([]byte(data), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Name != "gate" || plan.Selection.Stage != "integrate" || plan.Selection.Target != "develop" {
		t.Fatalf("unexpected plan %s", data)
	}
	ciTarget = "other"
	if err := ciCmd.RunE(ciCmd, nil); err == nil {
		t.Fatal("unmapped target accepted")
	}
}
