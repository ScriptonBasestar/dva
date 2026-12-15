package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestCISelectedLookup(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(t.TempDir(), "absent-state")
	t.Setenv("XDG_STATE_HOME", state)
	t.Setenv("DVA_CI_TARGET", "inherited")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	gitIn(t, dir, "init", "-q")
	const text = `ci:
  profiles:
    dev:
      timeout: 1m
      steps:
        - name: unrelated
          run: touch unrelated
        - name: prepare
          run: touch prepared
          reuse: {inputs: [dva.yml], tools: [git], max_age: 1h}
      selection_steps:
        - name: docs
          run: touch checked
          target_pattern: '[a-z]+'
          depends_on: [prepare]
          reuse: {inputs: [dva.yml], tools: [git], max_age: 1h, probes: ["touch probed"]}
        - name: lint
          run: touch linted
`
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "dva.yml")
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	withEnvPolicyGlobals(t, c, true)
	oldContext := ciCmd.Context()
	oldLookup, oldStep, oldTarget := ciLookup, ciStep, ciTarget
	t.Cleanup(func() {
		ciCmd.SetContext(oldContext)
		ciLookup, ciStep, ciTarget = oldLookup, oldStep, oldTarget
	})
	ciCmd.SetContext(t.Context())
	ciLookup = true
	var previousKey, previousProfile string
	for _, selection := range []ciSelection{{"docs", "one"}, {"docs", "two"}, {"lint", ""}} {
		ciStep, ciTarget = selection.Step, selection.Target
		data := captureStdout(t, func() { err = ciCmd.RunE(ciCmd, []string{"dev"}) })
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			cirun.LookupReport
			Selection ciSelection `json:"selection"`
		}
		if err := json.Unmarshal([]byte(data), &got); err != nil {
			t.Fatal(err)
		}
		if got.Selection != selection || got.Covered || !strings.HasPrefix(got.Profile, "dev.selection.") {
			t.Fatalf("unexpected lookup scope: %s", data)
		}
		if selection.Step == "lint" {
			if len(got.Steps) != 1 || got.Steps[0].Name != "lint" {
				t.Fatalf("unexpected targetless steps: %s", data)
			}
			continue
		}
		if len(got.Steps) != 2 || got.Steps[0].Name != "prepare" || got.Steps[1].Name != "docs" ||
			got.Steps[1].Reason != "lookup does not execute probes" {
			t.Fatalf("unexpected dependency or probe handling: %s", data)
		}
		if got.Profile == previousProfile || got.Steps[0].Key == "" || got.Steps[0].Key == previousKey {
			t.Fatalf("target did not isolate prerequisite and profile: %s", data)
		}
		previousKey, previousProfile = got.Steps[0].Key, got.Profile
	}
	for _, path := range []string{state, filepath.Join(dir, "unrelated"), filepath.Join(dir, "prepared"),
		filepath.Join(dir, "checked"), filepath.Join(dir, "probed"), filepath.Join(dir, "linted")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("lookup created %s: %v", path, err)
		}
	}
}
