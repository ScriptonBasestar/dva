package cli

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/cobra"
)

func TestManualAgentArgsBeforeRouting(t *testing.T) {
	for _, tc := range []struct {
		argv, want string
		enabled    bool
		limit      int
	}{
		{"plan --llm --max-rows 2 --dry-run", "plan --dry-run", true, 2},
		{"ps --max-rows=2 --llm", "ps", true, 2},
		{"plan --llm=false --dry-run", "plan --dry-run", false, defaultAgentRows},
		{"ps --llm -- --max-rows 2 --llm", "ps -- --max-rows 2 --llm", true, defaultAgentRows},
		{"ps --max-rows 4", "ps --max-rows 4", false, defaultAgentRows},
		{"ps --max-rows 4 -- --llm", "ps --max-rows 4 -- --llm", false, defaultAgentRows},
		{"ps --llm --json -- --max-rows 2", "ps --json -- --max-rows 2", false, defaultAgentRows},
	} {
		got, limit, err := manualAgentArgs(strings.Fields(tc.argv), tc.enabled, false)
		if err != nil || limit != tc.limit || !slices.Equal(got, strings.Fields(tc.want)) {
			t.Fatalf("%s: %v %d %v", tc.argv, got, limit, err)
		}
	}
	for _, bad := range []string{"--llm=bad", "--llm --max-rows --dry-run", "--llm --max-rows -- 1", "--max-rows=-1"} {
		if _, _, err := manualAgentArgs(strings.Fields(bad), true, false); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestMixedAgentLimitNeverReachesExternalCommand(t *testing.T) {
	oldArgs, oldMode := os.Args, llmOutput
	defer func() { os.Args, llmOutput = oldArgs, oldMode }()
	llmOutput = false
	for _, line := range []string{
		"compose ps --llm --max-rows 2 --json",
		"up plan --max-rows=2 --json --llm --dry-run",
		"compose ps --llm=false --max-rows 2",
		"--llm compose ps --max-rows 2 --json",
	} {
		os.Args = append([]string{"dva"}, strings.Fields(line)...)
		cmd := &cobra.Command{RunE: func(_ *cobra.Command, args []string) error {
			t.Fatalf("dispatched %q as %v", line, args)
			return nil
		}}
		wrapAgentFlags(cmd)
		args := os.Args[2:]
		if os.Args[1] == "--llm" {
			args = args[1:]
		}
		if err := cmd.RunE(cmd, args); err == nil || !strings.Contains(err.Error(), "--max-rows requires agent output") {
			t.Fatalf("%q: %v", line, err)
		}
	}
}

func TestAgentOutputSelection(t *testing.T) {
	oldJSON, oldLLM, oldLimit := jsonOutput, llmOutput, agentRows
	defer func() { jsonOutput, llmOutput, agentRows = oldJSON, oldLLM, oldLimit; output.SetAgentOutput("", 0) }()
	for _, tc := range []struct {
		env            string
		args           []string
		json, llm, bad bool
	}{
		{"", nil, false, false, false},
		{"llm", nil, true, true, false},
		{"llm", []string{"--json"}, true, false, false},
		{"llm", []string{"--llm=false"}, false, false, false},
		{"", []string{"--llm", "--max-rows", "2"}, true, true, false},
		{"", []string{"--llm", "--json"}, true, false, false},
		{"", []string{"--", "--llm"}, false, false, false},
		{"", []string{"--llm", "--max-rows", "0"}, true, true, true},
	} {
		t.Setenv("DVA_OUTPUT", tc.env)
		cmd := &cobra.Command{Use: "dva"}
		declareOutput(cmd, outputJSONDoc)
		f := cmd.PersistentFlags()
		f.BoolVar(&jsonOutput, "json", false, "")
		f.BoolVar(&llmOutput, "llm", false, "")
		f.IntVar(&agentRows, "max-rows", defaultAgentRows, "")
		llmOutput = os.Getenv("DVA_OUTPUT") == "llm"
		if err := cmd.ParseFlags(tc.args); err != nil {
			t.Fatal(err)
		}
		err := configureAgentOutput(cmd)
		if (err != nil) != tc.bad || jsonOutput != tc.json || llmOutput != tc.llm {
			t.Fatalf("%+v: json=%v llm=%v err=%v", tc, jsonOutput, llmOutput, err)
		}
	}
}

func TestAgentLogKeepsFailureTail(t *testing.T) {
	var l agentLog
	for _, chunk := range []string{strings.Repeat("x", 5000), "last"} {
		if n, err := l.Write([]byte(chunk)); err != nil || n != len(chunk) {
			t.Fatal(n, err)
		}
	}
	if l.omitted != 908 || len(l.tail) != 4096 || !strings.HasSuffix(string(l.tail), "last") {
		t.Fatal(l.omitted, len(l.tail))
	}
}
