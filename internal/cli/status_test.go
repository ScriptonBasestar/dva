package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestWholeStackStatusReportsMalformedCompose(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			fake := filepath.Join(dir, "docker")
			script := "#!/bin/sh\nprintf '%s\\n' '{\"Service\":\"db\",\"Names\":\"db\",\"State\":\"running\"}' '{\"Names\":42}'\n"
			if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			useConfig(t, `version: "0.1.0"
stack:
  app:
    default_runner: script
    order: 1
    runners:
      script: {up: "true"}
  db:
    default_runner: compose
    order: 2
    runners:
      compose: {files: ["compose.yml"]}
`)
			oldJSON, oldAll := jsonOutput, statusAll
			jsonOutput, statusAll = format == "json", true
			t.Cleanup(func() { jsonOutput, statusAll = oldJSON, oldAll })
			var err error
			out := captureStdout(t, func() { err = statusCmd.RunE(&cobra.Command{}, nil) })
			if err == nil || !strings.Contains(err.Error(), "compose service info") {
				t.Fatalf("status error = %v", err)
			}
			if format == "json" {
				var result struct {
					Stack []struct {
						Name  string `json:"name"`
						Error string `json:"error"`
					} `json:"stack"`
					Error string `json:"error"`
				}
				if e := json.Unmarshal([]byte(out), &result); e != nil {
					t.Fatalf("invalid JSON %q: %v", out, e)
				}
				if len(result.Stack) != 2 || result.Stack[0].Name != "app" || result.Stack[1].Name != "db" || result.Stack[1].Error == "" || result.Error == "" {
					t.Fatalf("missing partial state/error: %+v", result)
				}
			} else if !strings.Contains(out, "app") || !strings.Contains(out, "db") || !strings.Contains(out, "compose service info") {
				t.Fatalf("missing partial state/error: %s", out)
			}
		})
	}
}
