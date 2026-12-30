package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestQueueOnlyProfile(t *testing.T) {
	dir := t.TempDir()
	const manifest = `ci:
  profiles:
    commit:
      queue_only: true
      timeout: 1m
      admission:
        class: heavy
        priority: normal
        wait_timeout: 10s
      steps:
        - name: all
          run: touch executed
      selection_steps:
        - name: verify
          run: touch executed
`
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir, config.ForCI())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(ciSupervisorEnv, "")
	if err := os.Unsetenv(ciSupervisorEnv); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIPECHAIN_BUILD_ID", "")
	for _, tc := range []struct {
		name string
		args []string
		step string
	}{
		{"direct", nil, ""},
		{"partial", nil, "verify"},
		{"working copy", []string{"--queue", "--wait", "1m"}, ""},
		{"plan", []string{"--plan"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withEnvPolicyGlobals(t, c, true)
			old := ciStep
			t.Cleanup(func() { ciStep = old })
			ciStep = tc.step
			cmd := queueFlags(t, tc.args...)
			cmd.SetContext(t.Context())
			var runErr error
			data := captureStdout(t, func() { runErr = ciCmd.RunE(cmd, []string{"commit"}) })
			if ciPlan {
				var plan struct {
					Profile struct {
						QueueOnly bool `json:"queue_only"`
					} `json:"profile"`
				}
				if runErr != nil || json.Unmarshal([]byte(data), &plan) != nil || !plan.Profile.QueueOnly {
					t.Fatalf("missing queue policy: %s %v", data, runErr)
				}
			} else if runErr == nil || !strings.Contains(runErr.Error(), "queue_only") {
				t.Fatalf("expected queue_only rejection, got %v", runErr)
			}
			if _, err := os.Stat(filepath.Join(dir, "executed")); !os.IsNotExist(err) {
				t.Fatalf("unexpected step execution: %v", err)
			}
		})
	}
}
