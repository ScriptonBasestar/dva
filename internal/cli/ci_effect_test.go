package cli

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCICommandEffects(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"queue list --consolidation --json", "read-only"},
		{"queue list --sources --all --runtime codex --json", "read-only"},
		{"queue list --review --limit 2 --llm", "read-only"},
		{"queue summary --json", "read-only"},
		{"queue result 20261229T024440Z-df814a1f --standard --json", "read-only"},
		{"queue result 20261229T024440Z-df814a1f --require-standard-pass " + strings.Repeat("a", 64) + " --json", "read-only"},
		{"queue result 20261229T024440Z-df814a1f --require-standard-pass --queue", "unknown"},
		{"history --profile full --limit 5 --json", "read-only"},
		{"show abcdef12 --json", "read-only"},
		{"compare abcdef12 abcdef13", "read-only"},
		{"queue list --consolidation --review", "unknown"},
		{"queue list --consolidation --all", "unknown"},
		{"queue list --consolidation --sources", "unknown"},
		{"queue list --consolidation --consolidation", "unknown"},
		{"queue list --unknown", "unknown"},
		{"queue list --json --all", "unknown"},
		{"queue list --sources --host --queue", "unknown"},
		{"queue list --consolidation -- drain", "unknown"},
		{"history --fresh", "unknown"},
		{"queue drain", "execution"},
		{"queue cancel abc", "queue-mutation"},
		{"queue prune --apply abc", "queue-mutation"},
		{"run history", "execution"},
		{"full", "execution"},
		{"full --queue --head " + strings.Repeat("a", 40) + " --queue-purpose required", "queue-intake"},
	} {
		args := strings.Fields(tc.input)
		cmd := queueClassifyCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		if err := cmd.RunE(cmd, append([]string{"--effect", "--"}, args...)); err != nil {
			t.Fatal(err)
		}
		var got ciEffect
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Schema != "dva-ci-effect/1" || got.Effect != tc.want || !slices.Equal(got.Args, args) {
			t.Errorf("%q: got %s, want %s (%v)", tc.input, out.String(), tc.want, err)
		}
	}
}
