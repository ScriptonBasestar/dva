package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/pflag"
)

func TestCIListJSONCommandDoesNotExecuteChecks(t *testing.T) {
	dir := t.TempDir()
	manifest := `ci:
  contract: standard
  checks:
    lint:
      run: touch ci-list-executed
  dev:
    steps: [{uses: lint}]
  commit:
    steps: [{uses: lint}]
  integrate:
    steps: [{uses: lint}]
  full:
    steps: [{uses: lint}]
  profiles:
    quick:
      kind: test
      steps: [{name: smoke, run: "true"}]
`
	if err := os.WriteFile(dir+"/dva.yml", []byte(manifest), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir, config.ForCI())
	if err != nil {
		t.Fatal(err)
	}
	withEnvPolicyGlobals(t, c, true)
	oldList := ciList
	ciList = true
	t.Cleanup(func() { ciList = oldList })
	var flagChanges []*pflag.Flag
	ciCmd.Flags().VisitAll(func(flag *pflag.Flag) {
		flagChanges = append(flagChanges, flag)
	})
	ciCmd.InheritedFlags().VisitAll(func(flag *pflag.Flag) {
		flagChanges = append(flagChanges, flag)
	})
	oldChanged := make(map[*pflag.Flag]bool, len(flagChanges))
	for _, flag := range flagChanges {
		oldChanged[flag] = flag.Changed
		flag.Changed = false
	}
	ciCmd.InheritedFlags().Lookup("json").Changed = true
	t.Cleanup(func() {
		for flag, changed := range oldChanged {
			flag.Changed = changed
		}
	})
	var runErr error
	data := captureStdout(t, func() { runErr = ciCmd.RunE(ciCmd, nil) })
	if runErr != nil {
		t.Fatal(runErr)
	}
	var result struct {
		Schema              string          `json:"schema"`
		Contract            string          `json:"contract"`
		ContractRevision    string          `json:"contract_revision"`
		RequiredEntrypoints []string        `json:"required_entrypoints"`
		OptionalProfiles    []string        `json:"optional_profiles"`
		Checks              []string        `json:"checks"`
		Definition          json.RawMessage `json:"standard_definition"`
	}
	if err := json.Unmarshal([]byte(data), &result); err != nil {
		t.Fatalf("decode --list response %q: %v", data, err)
	}
	if result.Schema != "dva-ci-list/1" || result.Contract != config.StandardCIContract || result.ContractRevision != config.StandardCIContractRevision {
		t.Fatalf("unexpected CI list response: %#v", result)
	}
	if len(result.RequiredEntrypoints) != 4 || result.RequiredEntrypoints[0] != "dev" || result.RequiredEntrypoints[3] != "full" || len(result.OptionalProfiles) != 1 || result.OptionalProfiles[0] != "quick" || len(result.Checks) != 1 || result.Checks[0] != "lint" || !json.Valid(result.Definition) {
		t.Fatalf("unexpected CI list contents: %#v", result)
	}
	var definition struct {
		Entrypoints []config.StandardCIEntrypoint `json:"entrypoints"`
	}
	if err := json.Unmarshal(result.Definition, &definition); err != nil || len(definition.Entrypoints) != 4 || definition.Entrypoints[0].Purpose == "" {
		t.Fatalf("standard definition omits pinned entrypoint metadata: %#v, err %v", definition, err)
	}
	var emittedDefinition, pinnedDefinition any
	if err := json.Unmarshal(result.Definition, &emittedDefinition); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(config.StandardCIContractDefinition(), &pinnedDefinition); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(emittedDefinition, pinnedDefinition) {
		t.Fatalf("--list standard_definition drifted from the pinned CI contract:\nemitted: %#v\npinned:  %#v", emittedDefinition, pinnedDefinition)
	}
	if _, err := os.Stat(dir + "/ci-list-executed"); !os.IsNotExist(err) {
		t.Fatalf("CI list command ran a check: %v", err)
	}
}

func TestCIListRequiresJSON(t *testing.T) {
	oldJSON, oldList := jsonOutput, ciList
	jsonOutput, ciList = true, true
	jsonFlag := ciCmd.InheritedFlags().Lookup("json")
	oldChanged := jsonFlag.Changed
	jsonFlag.Changed = false
	t.Cleanup(func() { jsonOutput, ciList = oldJSON, oldList })
	t.Cleanup(func() { jsonFlag.Changed = oldChanged })
	if err := ciCmd.RunE(ciCmd, nil); err == nil || err.Error() != "--list requires --json" {
		t.Fatalf("--list without --json error = %v", err)
	}
}

func TestCIListJSONValidationErrorIsParseable(t *testing.T) {
	output.ResetStdoutDocument()
	t.Cleanup(output.ResetStdoutDocument)
	oldJSON, oldList := jsonOutput, ciList
	jsonOutput, ciList = true, true
	jsonFlag := ciCmd.InheritedFlags().Lookup("json")
	oldChanged := jsonFlag.Changed
	jsonFlag.Changed = false
	t.Cleanup(func() { jsonOutput, ciList = oldJSON, oldList; jsonFlag.Changed = oldChanged })
	err := ciCmd.RunE(ciCmd, nil)
	if err == nil {
		t.Fatal("expected --list validation error")
	}
	data := captureStdout(t, func() { emitFailureJSONFor(err) })
	var envelope struct {
		Error struct {
			Message  string `json:"message"`
			ExitCode int    `json:"exit_code"`
		} `json:"error"`
	}
	if decodeErr := json.Unmarshal([]byte(data), &envelope); decodeErr != nil || envelope.Error.Message != "--list requires --json" || envelope.Error.ExitCode == 0 {
		t.Fatalf("CI list error is not a parseable JSON envelope: %q (decode err %v)", data, decodeErr)
	}
}

func TestCIHelpPublishesListCapabilityLine(t *testing.T) {
	oldOut, oldErr := ciCmd.OutOrStdout(), ciCmd.ErrOrStderr()
	var out bytes.Buffer
	ciCmd.SetOut(&out)
	ciCmd.SetErr(&out)
	t.Cleanup(func() {
		ciCmd.SetOut(oldOut)
		ciCmd.SetErr(oldErr)
	})
	if err := ciCmd.Help(); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out.String(), "\n")
	want := "Use --list --json to inspect available entrypoints, optional profiles, and reusable checks without running commands."
	content := out.String()
	for _, entrypoint := range config.StandardCIEntrypoints() {
		wantEntry := entrypoint.Name + " — " + entrypoint.Purpose + ". " + entrypoint.Description
		if !strings.Contains(content, wantEntry) {
			t.Errorf("CI help entrypoint metadata drifted from the pinned CI contract; missing %q", wantEntry)
		}
	}
	if !slices.Contains(lines, want) || !strings.Contains(content, "When ci.contract is standard, these four entrypoints are required:") || !strings.Contains(content, "dev — Get fast feedback while editing") || !strings.Contains(content, "These entrypoints do not automatically include one another") || !strings.Contains(content, "Reusable command bodies belong in ci.checks") || !strings.Contains(content, "Legacy configurations without ci.contract: standard") || !slices.Contains(lines, "Local receipt commands: history, show, compare, stats (read-only v1)") {
		t.Fatalf("help omits a standalone CI capability line:\n%s", out.String())
	}
}

func TestCIPlanIncludesStandardContractAndExpandedChecks(t *testing.T) {
	profile := config.CIProfile{Timeout: "2m", WarnAfter: "1m", Steps: []config.CIStep{{Name: "lint", Run: "make lint"}}}
	data := captureStdout(t, func() {
		if err := printCIPlanForContract("dev", profile, config.StandardCIContract); err != nil {
			t.Fatal(err)
		}
	})
	var result struct {
		Contract         string `json:"contract"`
		ContractRevision string `json:"contract_revision"`
		Entrypoint       string `json:"entrypoint"`
		Scope            string `json:"scope"`
	}
	if err := json.Unmarshal([]byte(data), &result); err != nil {
		t.Fatal(err)
	}
	if result.Contract != config.StandardCIContract || result.ContractRevision != config.StandardCIContractRevision || result.Entrypoint != "dev" || result.Scope != "full" {
		t.Fatalf("plan is missing standard CI metadata: %#v", result)
	}
}
