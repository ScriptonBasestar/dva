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
	if _, _, err := agentContractProcess(t, "TestAgentContractCIProcess", dir, env, "ci", "--budget", "push", "--queue", "--json"); err == nil {
		t.Fatal("accepted queue execution")
	}
}
