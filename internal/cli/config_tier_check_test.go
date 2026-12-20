package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/output"
)

const testTierVocabulary = `{
  "schema_version": 1,
  "aliases": {
    "deployment_tier": {
      "development": ["dev", "devel"],
      "test": ["tst", "testing", "qa"],
      "staging": ["stg"],
      "production": ["prod", "prd"]
    },
    "runtime_mode": {
      "development": ["dev"],
      "test": ["testing"],
      "production": ["prod"]
    }
  },
  "deployment_tier_groups": {"nonprod": ["development", "test", "staging"]}
}`

func TestTierCheck(t *testing.T) {
	vocabulary := filepath.Join(t.TempDir(), "vocabulary.json")
	if err := os.WriteFile(vocabulary, []byte(testTierVocabulary), 0600); err != nil {
		t.Fatal(err)
	}
	// An invalid project and conflicting ambient inputs cannot affect the explicit comparison.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte("invalid: ["), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	t.Setenv("DVA_FILE", filepath.Join(dir, "dva.yml"))
	t.Setenv("ENVIRONMENT", "production")
	oldJSON := jsonOutput
	jsonOutput = true
	t.Cleanup(func() { jsonOutput = oldJSON; output.ResetStdoutDocument() })

	for _, tc := range []struct {
		name     string
		args     []string
		want     tierCheckResult
		conflict bool
	}{
		{
			name: "QA proposed and product-resolved test",
			args: []string{"--proposed-tier", "qa", "--effective-tier", "test", "--runtime-mode", "prod"},
			want: tierCheckResult{Effective: "test", Proposed: "qa", Canonical: "test", RuntimeMode: "prod", CanonicalMode: "production", Status: "consistent"},
		},
		{
			name:     "legacy test selected staging",
			args:     []string{"--proposed-tier", "test", "--effective-tier", "staging"},
			want:     tierCheckResult{Effective: "staging", Proposed: "test", Canonical: "test", Status: "conflict"},
			conflict: true,
		},
		{
			name: "proposed without effective tier",
			args: []string{"--proposed-tier", "prd"},
			want: tierCheckResult{Proposed: "prd", Canonical: "production", Status: "unverified"},
		},
		{
			name: "effective without proposed tier",
			args: []string{"--effective-tier", "staging"},
			want: tierCheckResult{Effective: "staging", Status: "unverified"},
		},
		{
			name: "same staging and separate runtime mode",
			args: []string{"--effective-tier", "staging", "--proposed-tier", "stg", "--runtime-mode", "testing"},
			want: tierCheckResult{Effective: "staging", Proposed: "stg", Canonical: "staging", RuntimeMode: "testing", CanonicalMode: "test", Status: "consistent"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output.ResetStdoutDocument()
			cmd := newTierCheckCommand()
			cmd.SetArgs(append([]string{"--vocabulary", vocabulary, "--target", "remote/QA-Stg_01"}, tc.args...))
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			var err error
			stdout := captureStdout(t, func() {
				err = cmd.Execute()
				if err != nil {
					emitFailureJSONFor(err)
				}
			})
			if (err != nil) != tc.conflict {
				t.Fatalf("unexpected error %v", err)
			}
			var report tierCheckResult
			if err := json.Unmarshal([]byte(stdout), &report); err != nil {
				t.Fatalf("expected one JSON document: %v", err)
			}
			tc.want.Target = "remote/QA-Stg_01"
			if report != tc.want {
				t.Fatalf("got %+v, want %+v", report, tc.want)
			}
		})
	}
}

func TestTierCheckInvalidInputs(t *testing.T) {
	vocabulary := filepath.Join(t.TempDir(), "vocabulary.json")
	if err := os.WriteFile(vocabulary, []byte(testTierVocabulary), 0600); err != nil {
		t.Fatal(err)
	}
	tests := [][]string{
		{"--effective-tier", "qa"}, {"--effective-tier", ""},
		{"--runtime-mode", "staging"}, {"--runtime-mode", "qa"}, {"--runtime-mode", ""},
	}
	for _, invalid := range []string{"stage", "live", "local", "remote", "nonprod", "STG", " stg", "prod ", "unknown", ""} {
		tests = append(tests, []string{"--proposed-tier", invalid})
	}
	oldJSON := jsonOutput
	jsonOutput = false
	t.Cleanup(func() { jsonOutput = oldJSON })
	for _, args := range tests {
		t.Run(strings.Join(args, "="), func(t *testing.T) {
			cmd := newTierCheckCommand()
			cmd.SetArgs(append([]string{"--vocabulary", vocabulary, "--target", "opaque"}, args...))
			cmd.SilenceErrors, cmd.SilenceUsage = true, true
			if err := cmd.Execute(); err == nil {
				t.Fatalf("invalid input accepted: %v", args)
			}
		})
	}
}

func TestTierCheckVocabulary(t *testing.T) {
	oldJSON := jsonOutput
	jsonOutput = false
	t.Cleanup(func() { jsonOutput = oldJSON })
	for _, invalid := range []string{
		`{}`,
		strings.Replace(testTierVocabulary, `"schema_version": 1`, `"schema_version": 2`, 1),
		strings.Replace(testTierVocabulary, `["dev", "devel"]`, `["qa"]`, 1),
		strings.Replace(testTierVocabulary, `["dev", "devel"]`, `["development"]`, 1),
		strings.Replace(testTierVocabulary, `["dev", "devel"]`, `[" DEV"]`, 1),
		strings.Replace(testTierVocabulary, `"runtime_mode"`, `"unrelated_axis"`, 1),
		strings.Replace(testTierVocabulary, `["dev", "devel"]`, `null`, 1),
		strings.Replace(testTierVocabulary, `["dev", "devel"]`, `[null]`, 1),
		strings.Replace(testTierVocabulary, `"schema_version": 1`, `"schema_version": 1, "schema_version": 1`, 1),
		strings.Replace(testTierVocabulary, `"development": ["dev", "devel"]`, `"development": ["dev"], "development": ["devel"]`, 1),
		strings.Replace(testTierVocabulary, `"schema_version": 1`, `"Schema_Version": 1`, 1),
	} {
		vocabulary := filepath.Join(t.TempDir(), "vocabulary.json")
		if err := os.WriteFile(vocabulary, []byte(invalid), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := newTierCheckCommand()
		cmd.SetArgs([]string{"--vocabulary", vocabulary, "--target", "opaque", "--proposed-tier", "dev"})
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		if err := cmd.Execute(); err == nil {
			t.Fatal("invalid vocabulary accepted")
		}
	}
}

func TestTierCheckHumanOutput(t *testing.T) {
	vocabulary := filepath.Join(t.TempDir(), "vocabulary.json")
	if err := os.WriteFile(vocabulary, []byte(testTierVocabulary), 0600); err != nil {
		t.Fatal(err)
	}
	oldJSON := jsonOutput
	jsonOutput = false
	t.Cleanup(func() { jsonOutput = oldJSON })
	cmd := newTierCheckCommand()
	var buf bytes.Buffer
	cmd.SetOut(&buf)
	cmd.SetArgs([]string{"--vocabulary", vocabulary, "--target", "stage-custom", "--proposed-tier", "qa", "--effective-tier", "test"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `Target: "stage-custom"`) ||
		!strings.Contains(buf.String(), `Proposed tier: "qa" => "test"`) ||
		!strings.Contains(buf.String(), "Status: consistent") {
		t.Fatalf("unexpected output %s", buf.String())
	}
}
