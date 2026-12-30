package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Walk the real tree, not the curated manifest. Include hidden and nested
// commands, and reject local flags that shadow a common output option.
func TestCommandOutputContracts(t *testing.T) {
	var walk func(*cobra.Command)
	walk = func(cmd *cobra.Command) {
		switch cmd.CommandPath() {
		case "dva help", "dva completion", "dva completion bash", "dva completion fish",
			"dva completion zsh", "dva completion powershell", "dva __complete", "dva __completeNoDesc":
			// Supplied by Cobra, outside DVA's registration API.
		default:
			policy := commandOutput(cmd)
			if policy == "" {
				t.Errorf("%s: declare an output policy with registerCommands", cmd.CommandPath())
			}
			if cmd.DisableFlagParsing != (policy == outputForward || policy == outputProtocol) {
				t.Errorf("%s: flag ownership disagrees with %q", cmd.CommandPath(), policy)
			}
			if cmd != rootCmd {
				// LocalFlags merges inherited flags into package-level commands.
				// Inspect both sets directly so this walk cannot change later tests.
				check := func(flag *pflag.Flag) {
					common := rootCmd.PersistentFlags()
					if inherited := common.Lookup(flag.Name); inherited != nil && inherited != flag {
						t.Errorf("%s shadows --%s", cmd.CommandPath(), flag.Name)
					}
					if flag.Shorthand != "" {
						if inherited := common.ShorthandLookup(flag.Shorthand); inherited != nil && inherited != flag {
							t.Errorf("%s shadows -%s", cmd.CommandPath(), flag.Shorthand)
						}
					}
				}
				cmd.Flags().VisitAll(check)
				cmd.PersistentFlags().VisitAll(check)
			}
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(rootCmd)
}

func TestOutputFormatsAndAliases(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte("version: \"0.1.22\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"validate", "config validate", "manifest", "ls", "config show"} {
		args := strings.Fields(command + " -o json --compact")
		out, stderr, err := agentContractStreams(t, "TestAgentContractProcess", dir, nil, args...)
		if err != nil || !json.Valid(out) || bytes.Count(out, []byte("\n")) != 1 {
			t.Fatalf("%v: %v %s %s", args, err, stderr, out)
		}
	}
	for _, command := range []string{"manifest --json -f yaml", "ls -f yaml --json", "ls -f yaml -f json", "config show --llm -f yaml", "ci history --summary --full", "ci queue window --pretty"} {
		_, _, err := agentContractStreams(t, "TestAgentContractProcess", dir, nil, strings.Fields(command)...)
		if err == nil {
			t.Errorf("accepted conflicting options: %s", command)
		}
	}
}

func TestManualOutputBoundary(t *testing.T) {
	for _, args := range []string{"--compact compose ps", "--max-rows 3 --output=json run app", "-ojson compose ps", "-q logs"} {
		if checkOutputPrefix(strings.Fields(args)) == nil {
			t.Fatalf("forwarded root option: %s", args)
		}
	}
	for _, args := range []string{"--json compose ps -q", "run app -- --compact", "--llm --max-rows 2 compose ps --output json"} {
		if err := checkOutputPrefix(strings.Fields(args)); err != nil {
			t.Fatalf("%s: %v", args, err)
		}
	}
}

func TestJSONOutputMatrix(t *testing.T) {
	dir := t.TempDir()
	config := "ci:\n  contract: standard\n"
	for _, name := range []string{"dev", "commit", "integrate", "full"} {
		config += "  " + name + ":\n    steps: [{name: smoke, run: 'echo a  b'}]\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	for _, query := range []string{"ci --list", "ci dev --plan"} {
		t.Run(query, func(t *testing.T) {
			var baseline [2]map[string]any
			for _, tc := range []struct {
				flags   string
				summary bool
				oneLine bool
			}{
				{"--json", false, false},
				{"--llm", true, true},
				{"", true, true},
				{"--json --compact", false, true},
				{"--compact", false, true},
				{"--pretty --full", false, false},
				{"--llm --full", false, true},
				{"--llm --pretty", true, false},
				{"--json --summary", true, false},
				{"--summary --compact --json", true, true},
				{"-o json --compact", false, true},
				{"--output=json", false, false},
				{"--llm --json", false, false},
				{"--json --llm", false, false},
			} {
				args := strings.Fields(query + " " + tc.flags)
				stdout, stderr, err := agentContractStreams(t, "TestAgentContractProcess", dir, []string{"CODEX_THREAD_ID=fixture"}, args...)
				var doc map[string]any
				if err != nil || stderr != "" || json.Unmarshal(stdout, &doc) != nil ||
					(bytes.Count(stdout, []byte("\n")) == 1) != tc.oneLine || (doc["full_output"] == "--json") != tc.summary {
					t.Fatalf("%v: err=%v stderr=%q stdout=%q", args, err, stderr, stdout)
				}
				i := 0
				if tc.summary {
					i = 1
				}
				if baseline[i] == nil {
					baseline[i] = doc
				} else if !reflect.DeepEqual(baseline[i], doc) {
					t.Fatalf("layout changed data: %v", args)
				}
			}
		})
	}
}

func TestOutputOnMissingQueueID(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		flags string
		line  bool
	}{
		{"--json", false},
		{"-o json", false},
		{"--json --compact", true},
		{"--output=json --summary --compact", true},
		{"--llm --pretty", false},
	} {
		args := strings.Fields("ci queue show " + tc.flags)
		out, stderr, err := agentContractStreams(t, "TestAgentContractProcess", dir, nil, args...)
		var envelope struct {
			Error struct {
				ExitCode int `json:"exit_code"`
			} `json:"error"`
		}
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok || exit.ExitCode() != 1 || stderr == "" || json.Unmarshal(out, &envelope) != nil ||
			envelope.Error.ExitCode != 1 || (bytes.Count(out, []byte("\n")) == 1) != tc.line {
			t.Fatalf("%v: err=%v stderr=%q stdout=%q", args, err, stderr, out)
		}
	}
}

func TestOutputSelectionAndDiagnostics(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		args string
		bad  bool
	}{
		{"version --output text", false},
		{"version -o json --quiet", false},
		{"version --json --verbose", false},
		{"version --output json -o text", true},
		{"version -o text --compact", true},
		{"version --output unknown", true},
		{"version --quiet --verbose", true},
		{"manifest --format yaml --summary", true},
	} {
		out, stderr, err := agentContractStreams(t, "TestAgentContractProcess", dir, []string{"DVA_OUTPUT=llm"}, strings.Fields(tc.args)...)
		if (err != nil) != tc.bad {
			t.Fatalf("%s: %v %q", tc.args, err, stderr)
		}
		if !tc.bad {
			if json.Valid(out) == strings.HasSuffix(tc.args, " text") || (stderr != "") != strings.HasSuffix(tc.args, "--verbose") {
				t.Fatalf("%s: stdout=%q stderr=%q", tc.args, out, stderr)
			}
		}
	}
}
