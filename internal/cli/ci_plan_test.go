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
	t.Setenv("PIPECHAIN_BUILD_ID", "private-build-id")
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
	data := captureStdout(t, func() { runErr = ciCmd.RunE(ciCmd, []string{"commit"}) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	var plan struct {
		Dispatch struct {
			Owner string `json:"queue_owner"`
		} `json:"dispatch"`
		Schema        string           `json:"schema"`
		ProfileSHA256 string           `json:"profile_sha256"`
		BudgetKind    ciPlanBudgetKind `json:"budget_kind"`
		Profile       config.CIProfile `json:"profile"`
	}
	if err := json.Unmarshal([]byte(data), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.ProfileSHA256 != "" || strings.Contains(data, "\"profile_sha256\"") {
		t.Fatalf("plan exposes digest of hidden environment: %s", data)
	}
	if plan.Dispatch.Owner != "pipechain" || strings.Contains(data, "private-build-id") {
		t.Fatalf("unexpected queue ownership in plan %s", data)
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

func TestCIPlanDigestRespectsRedactedEnvironment(t *testing.T) {
	tests := []struct {
		name    string
		profile config.CIProfile
		show    bool
	}{
		{name: "no environment", profile: config.CIProfile{Steps: []config.CIStep{{Name: "check"}}}, show: true},
		{name: "step environment", profile: config.CIProfile{Steps: []config.CIStep{{Environment: map[string]string{"TOKEN": "weak"}}}}},
		{name: "OCI environment", profile: config.CIProfile{Steps: []config.CIStep{{OCI: &config.CIOCI{Environment: map[string]string{"TOKEN": "weak"}}}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var printErr error
			data := captureStdout(t, func() { printErr = printCIPlan("commit", tc.profile) })
			if printErr != nil {
				t.Fatal(printErr)
			}
			var plan map[string]json.RawMessage
			if err := json.Unmarshal([]byte(data), &plan); err != nil {
				t.Fatal(err)
			}
			raw, present := plan["profile_sha256"]
			if present != tc.show {
				t.Fatalf("digest presence = %v, want %v", present, tc.show)
			}
			if tc.show {
				var got string
				if err := json.Unmarshal(raw, &got); err != nil {
					t.Fatal(err)
				}
				want, err := profileSHA256(tc.profile)
				if err != nil || got != want {
					t.Fatalf("digest = %q, want %q, error %v", got, want, err)
				}
			}
		})
	}
}

func TestCIPlanWithoutProfileUsesDevDefault(t *testing.T) {
	steps := "      steps:\n        - name: check\n          run: touch executed\n"
	cases := []struct {
		name, manifest, wantName, wantErr string
	}{
		{"dev declared", "ci:\n  profiles:\n    dev:\n      timeout: 1m\n" + steps + "    commit:\n" + steps, "dev", ""},
		{"dev undeclared", "ci:\n  profiles:\n    commit:\n" + steps, "", `"dev" is not defined ("dev" is the default when no profile is named; name one of the declared profiles: commit)`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(tc.manifest), 0600); err != nil {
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
			if tc.wantErr != "" {
				if runErr == nil || !strings.Contains(runErr.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want %q", runErr, tc.wantErr)
				}
				return
			}
			if runErr != nil {
				t.Fatal(runErr)
			}
			var plan struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal([]byte(data), &plan); err != nil || plan.Name != tc.wantName {
				t.Fatalf("plan name = %q (%v), want %q: %s", plan.Name, err, tc.wantName, data)
			}
			if _, err := os.Stat(filepath.Join(dir, "executed")); !os.IsNotExist(err) {
				t.Fatalf("plan executed a step: %v", err)
			}
		})
	}
}
