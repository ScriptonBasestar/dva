package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// agentContractProcess runs args through this test binary's helper branch of the
// named test and returns the single stdout document, stderr and the exit error.
func agentContractProcess(t *testing.T, test, dir string, env []string, args ...string) (map[string]json.RawMessage, string, error) {
	t.Helper()
	stdout, stderr, err := agentContractStreams(t, test, dir, env, args...)
	var doc map[string]json.RawMessage
	if len(stdout) > 0 {
		if decodeErr := json.Unmarshal(stdout, &doc); decodeErr != nil {
			t.Fatalf("stdout is not one JSON document: %v: %q", decodeErr, stdout)
		}
	}
	return doc, stderr, err
}

func agentContractStreams(t *testing.T, test, dir string, env []string, args ...string) ([]byte, string, error) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^" + test + "$", "--"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + dir,
		"DVA_FILE=" + filepath.Join(dir, "dva.yml"),
		"DVA_AGENT_CONTRACT_HELPER=1",
		// Keep instrumented helper output separate from the parent and its stderr contract.
		"GOCOVERDIR=" + t.TempDir(),
	}, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.String(), err
}

// Execute is also the entire cmd/dva entry point. The helper runs it in a fresh
// process so Cobra globals, streams, environment defaults and exits are real.
func TestAgentContractProcess(t *testing.T) {
	if os.Getenv("DVA_AGENT_CONTRACT_HELPER") != "" {
		os.Args = append([]string{"dva"}, os.Args[3:]...)
		Execute()
		os.Exit(0)
	}

	dir := t.TempDir()
	config := filepath.Join(dir, "dva.yml")
	run := func(env string, args ...string) (map[string]json.RawMessage, string, error) {
		t.Helper()
		return agentContractProcess(t, "TestAgentContractProcess", dir, []string{"DVA_OUTPUT=" + env}, args...)
	}

	if err := os.WriteFile(config, []byte("version: '0.1.44'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty, stderr, err := run("", "manifest", "--json")
	if err != nil || stderr != "" {
		t.Fatalf("empty manifest: %v stderr=%q", err, stderr)
	}
	var emptyCommands map[string]json.RawMessage
	if err := json.Unmarshal(empty["dynamic_commands"], &emptyCommands); err != nil || len(emptyCommands) != 0 {
		t.Fatalf("empty dynamic commands: %s, %v", empty["dynamic_commands"], err)
	}

	fixture := "version: '0.1.44'\ninteraction:\n"
	for _, name := range []string{"alpha", "beta", "gamma"} {
		fixture += "  " + name + ":\n    command: 'echo ok'\n"
	}
	if err := os.WriteFile(config, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	full, stderr, err := run("llm", "manifest", "--json")
	if err != nil || stderr != "" {
		t.Fatalf("full manifest: %v stderr=%q", err, stderr)
	}
	var commands map[string]json.RawMessage
	if err := json.Unmarshal(full["dynamic_commands"], &commands); err != nil || len(commands) != 3 {
		t.Fatalf("full dynamic commands: %s, %v", full["dynamic_commands"], err)
	}
	compact, stderr, err := run("", "manifest", "--llm", "--max-rows", "1")
	if err != nil || stderr != "" {
		t.Fatalf("compact manifest: %v stderr=%q", err, stderr)
	}
	var summary struct {
		Names      []string `json:"names"`
		Omitted    int      `json:"omitted"`
		FullOutput string   `json:"full_output"`
	}
	if err := json.Unmarshal(compact["dynamic_commands"], &summary); err != nil {
		t.Fatal(err)
	}
	if len(summary.Names) != 1 || summary.Names[0] != "alpha" || summary.Omitted != 2 || summary.FullOutput != "--json" {
		t.Fatalf("compact dynamic commands: %+v", summary)
	}
	if err := os.Remove(config); err != nil {
		t.Fatal(err)
	}
	_, stderr, err = run("", "manifest", "--json")
	if err == nil || stderr == "" {
		t.Fatalf("missing configuration: err=%v stderr=%q", err, stderr)
	}
}
