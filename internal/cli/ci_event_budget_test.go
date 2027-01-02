//go:build darwin || linux

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEventBudgetQuery(t *testing.T) {
	dir := t.TempDir()
	env := []string{"XDG_CONFIG_HOME=" + dir, "DVA_CI_SUPERVISOR=invalid"}
	check := func(event, profile, limit string) {
		t.Helper()
		doc, stderr, err := agentContractProcess(t, "TestAgentContractCIProcess", dir, env, "ci", "--budget", event, "--json")
		scope := `"profile"`
		if event == "merge" {
			scope = `"publication"`
		}
		if err != nil || string(doc["budget_scope"]) != scope || string(doc["event"]) != `"`+event+`"` || string(doc["profile"]) != `"`+profile+`"` || string(doc["timeout_ms"]) != limit {
			t.Fatalf("%s: %v %s %s", event, err, stderr, doc)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "dva"), 0700); err != nil {
		t.Fatal(err)
	}
	write := func(file, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("dva/ci-budgets.yml", "global:\n  merge: {timeout: 1m}\n")
	check("merge", "merge", "30000")
	write("dva/ci-budgets.yml", "global:\n  merge: {timeout: 8s}\n")
	check("merge", "merge", "8000")
	base := "ci:\n  profiles:\n    dev: {timeout: 9s, steps: [{name: smoke, run: 'false'}]}\n"
	write("dva.yml", base)
	check("push", "dev", "9000")
	for _, name := range []string{"quick", "static", "affected", "full"} {
		write("dva.yml", base+"    "+name+": {timeout: 8s, steps: [{name: syntax, run: 'false'}]}\n")
		check(name, name, "8000")
	}
	write("dva.yml", base+"    push: {timeout: 12s, steps: [{name: smoke, run: 'false'}]}\n")
	check("push", "push", "12000")
	for _, tc := range []struct {
		event string
		env   []string
		want  string
	}{
		{"push", nil, ""},
		{"push", []string{"DVA_RESOURCE_POLICY=policy.json"}, "true"},
		{"push", []string{"DVA_RESOURCE_POLICY=policy.json", "DVA_RESOURCE_SUPERVISED=1"}, ""},
		{"dev", []string{"DVA_RESOURCE_POLICY=policy.json"}, ""},
	} {
		doc, stderr, err := agentContractProcess(t, "TestAgentContractCIProcess", dir, append(env, tc.env...), "ci", "--budget", tc.event, "--json")
		if err != nil || string(doc["supervised_admission_v2"]) != tc.want {
			t.Fatalf("budget %s: %v %s %s", tc.event, err, stderr, doc)
		}
		if tc.want == "true" && (string(doc["wait_timeout"]) != `"0s"` || string(doc["wait_timeout_ms"]) != "0" || string(doc["supervised_wait_ms"]) != "300000") {
			t.Fatalf("managed push missing default admission wait: %s", doc)
		}
	}
	if _, _, err := agentContractProcess(t, "TestAgentContractCIProcess", dir, env, "ci", "--budget", "push", "--queue", "--json"); err == nil {
		t.Fatal("accepted queue execution")
	}
}

func TestSupervisedAdmissionRejectsAlternateDispatch(t *testing.T) {
	dir := t.TempDir()
	spec := "ci:\n  profiles:\n    dev: {timeout: 9s, steps: [{name: smoke, run: 'touch executed'}]}\n"
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(spec), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"push"}, {"push", "--json"}, {"dev"}, {"run", "push"}, {"push", "--queue"},
		{"push", "--plan"}, {"push", "--static-only"}, {"push", "--step", "smoke"},
	} {
		cmd := append([]string{"ci", "--supervised-admission-v2"}, args...)
		_, stderr, err := agentContractStreams(t, "TestAgentContractCIProcess", dir, nil, cmd...)
		if err == nil {
			t.Fatalf("accepted %v without a supervisor: %s", cmd, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "executed")); !os.IsNotExist(err) {
		t.Fatalf("unexpected execution: %v", err)
	}
}
