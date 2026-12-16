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
		{"plan --llm --limit 2 --dry-run", "plan --dry-run", true, 2},
		{"ps --limit=2 --llm", "ps", true, 2},
		{"plan --llm=false --dry-run", "plan --dry-run", false, defaultAgentRows},
		{"ps --llm -- --limit 2 --llm", "ps -- --limit 2 --llm", true, defaultAgentRows},
		{"ps --limit 4", "ps --limit 4", false, defaultAgentRows},
	} {
		got, limit, err := manualAgentArgs(strings.Fields(tc.argv), tc.enabled)
		if err != nil || limit != tc.limit || !slices.Equal(got, strings.Fields(tc.want)) {
			t.Fatalf("%s: %v %d %v", tc.argv, got, limit, err)
		}
	}
	for _, bad := range []string{"--llm=bad", "--llm --limit --dry-run", "--llm --limit -- 1", "--limit=-1"} {
		if _, _, err := manualAgentArgs(strings.Fields(bad), true); err == nil {
			t.Fatalf("accepted %s", bad)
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
		{"", []string{"--llm", "--limit", "2"}, true, true, false},
		{"", []string{"--llm", "--json"}, true, false, false},
		{"", []string{"--", "--llm"}, false, false, false},
		{"", []string{"--llm", "--limit", "0"}, true, true, true},
	} {
		t.Setenv("DVA_OUTPUT", tc.env)
		cmd := &cobra.Command{Use: "dva"}
		f := cmd.PersistentFlags()
		f.BoolVar(&jsonOutput, "json", false, "")
		f.BoolVar(&llmOutput, "llm", false, "")
		f.IntVar(&agentRows, "limit", defaultAgentRows, "")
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
