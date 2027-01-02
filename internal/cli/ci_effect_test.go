package cli

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCICommandEffects(t *testing.T) {
	const keep = "queue supersede --keep 20261229T024440Z-df814a1f"
	for _, tc := range []struct{ input, want string }{
		{"--budget quick --json", "read-only"},
		{"--budget static", "read-only"},
		{"--budget affected", "read-only"},
		{"--budget push --json", "read-only"},
		{"route --head " + strings.Repeat("a", 40) + " --base " + strings.Repeat("b", 40) + " --json", "queue-intake"},
		{"route --head " + strings.Repeat("a", 40) + " --base " + strings.Repeat("b", 40) + " --remote-limit 2", "unknown"},
		{"route --head " + strings.Repeat("a", 40) + " --base " + strings.Repeat("b", 40) + " --dry-run", "unknown"},
		{"--budget merge", "read-only"},
		{"--budget unknown", "unknown"},
		{"--budget push --queue", "unknown"},
		{"queue list --consolidation --json", "read-only"},
		{"queue list --followups --json", "read-only"},
		{"queue list --followups", "unknown"},
		{"queue list --followups --summary --json", "unknown"},
		{"queue list --followups --all --json", "unknown"},
		{"queue list --review --followups --json", "unknown"},
		{"queue list --sources --all --runtime codex --json", "read-only"},
		{"queue list --review --max-rows 2 --llm", "read-only"},
		{"queue summary --json", "read-only"},
		{"queue shadow --json", "read-only"},
		{"queue shadow --queue", "unknown"},
		{"queue summary --llm --pretty", "read-only"},
		{"queue list --sources --host mst --output json --full --compact -q", "read-only"},
		{"queue list --review --summary --max-rows 3 --compact", "read-only"},
		{"queue list --max-rows 3 --full", "unknown"},
		{"queue list --sources --host --compact mst", "unknown"},
		{"queue list --review --sources --compact", "unknown"},
		{"queue list --compact --pretty", "unknown"},
		{"queue list --verbose -q", "unknown"},
		{"queue list --llm --llm=false", "unknown"},
		{"queue show 20261229T024440Z-df814a1f --with-binding -o json --compact", "read-only"},
		{"queue show 20261229T024440Z-df814a1f --with-binding --json --summary", "unknown"},
		{"queue explain 20261229T024440Z-df814a1f -o=json --pretty", "read-only"},
		{"queue result 20261229T024440Z-df814a1f --diagnostics --json --compact", "read-only"},
		{"queue window --class light --wait-timeout 1m --execution-timeout 2h --compact", "read-only"},
		{"queue window --class heavy --execution-timeout 2m --pretty", "unknown"},
		{"queue window --class light --execution-timeout 1s --policy /file --compact", "unknown"},
		{"queue drain --compact", "execution"},
		{"queue prune --summary", "queue-mutation"},
		{"queue cancel abc --pretty", "queue-mutation"},
		{keep + " --compact", "queue-mutation"},
		{"queue result 20261229T024440Z-df814a1f --standard --json", "read-only"},
		{"queue result 20261229T024440Z-df814a1f --require-standard-pass " + strings.Repeat("a", 64) + " --json", "read-only"},
		{"queue result 20261229T024440Z-df814a1f --require-standard-pass --queue", "unknown"},
		{"status", "read-only"},
		{"status --active-only --root /repo --json", "read-only"},
		{"status --json --root=/a --root /b --delta", "read-only"},
		{"status --root=/repo --active-only", "read-only"},
		{"status --active-only --json", "unknown"},
		{"status --delta", "unknown"},
		{"status --root /repo --active-only --delta", "unknown"},
		{"status --root /repo --active-only --active-only", "unknown"},
		{"status --root /repo --delta --delta", "unknown"},
		{"status --root=", "unknown"},
		{"status --root relative", "unknown"},
		{"status --root --wait", "unknown"},
		{"status --root /repo --queue", "unknown"},
		{"status --fresh", "unknown"},
		{"status --json --json", "unknown"},
		{"status --root /repo -- full", "unknown"},
		{"run status", "execution"},
		{"history --profile full --limit 5 --json", "read-only"},
		{"history --profile full --limit 5 --timing-summary --full --compact", "read-only"},
		{"history --limit 5 --summary --max-rows 2", "read-only"},
		{"history --limit 5 --full --max-rows 2", "unknown"},
		{"queue list --limit 3 --llm", "unknown"},
		{"history --summary --full", "unknown"},
		{"history --timing-summary --timing-summary", "unknown"},
		{"history --summary --summary --compact", "unknown"},
		{"history --profile --compact full", "unknown"},
		{"history --json --compact --fresh", "unknown"},
		{"stats --fields status_counts,duration_goal --summary", "read-only"},
		{"history --fields selected", "unknown"},
		{"stats --fields selected --fields verification", "unknown"},
		{"stats --fields selected,bogus", "unknown"},
		{"stats --fields selected,selected", "unknown"},
		{"stats --fields", "unknown"},
		{"stats --summary --full", "unknown"},
		{"stats --since 2h --output=json --summary --compact", "read-only"},
		{"stats --profile commit --since 7d --limit 100 --target-duration 30s --json", "read-only"},
		{"stats --target-duration 1m0.5s", "read-only"},
		{"history --target-duration 30s", "unknown"},
		{"stats --target-duration 1s --target-duration 2s", "unknown"},
		{"stats --target-duration", "unknown"},
		{"stats --target-duration 0s", "unknown"},
		{"stats --target-duration -1s", "unknown"},
		{"stats --target-duration 30", "unknown"},
		{"stats --target-duration 1s --fresh", "unknown"},
		{"stats --output json -ojson", "unknown"},
		{"show abcdef12 --llm=false --verbose", "read-only"},
		{"compare abcdef12 abcdef13 -ojson --pretty", "read-only"},
		{"logs " + strings.Repeat("a", 32) + " --json --compact", "read-only"},
		{"logs abcdef12 --compact", "unknown"},
		{"status --active-only --root /repo --json --compact", "read-only"},
		{"status --active-only --root /repo --delta --compact", "unknown"},
		{"status --output text", "unknown"},
		{"status --output", "unknown"},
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
		{keep, "queue-supersede-pending"},
		{keep + " --link-user 20261229T024440Z-df814a1e --json", "queue-supersede-pending"},
		{keep + " --link-user invalid", "queue-mutation"},
		{keep + " --link-user 20261229T024440Z-df814a1f", "queue-mutation"},
		{keep + " --json", "queue-supersede-pending"},
		{keep + " --refresh-target", "queue-supersede-refresh"},
		{keep + " --refresh-target --json", "queue-supersede-refresh"},
		{keep + " --include-running", "queue-mutation"},
		{keep + " --refresh-target --include-running=true", "queue-mutation"},
		{keep + " --refresh-target --refresh-target", "queue-mutation"},
		{keep + " --json --json", "queue-mutation"},
		{keep + " --keep 20261229T024440Z-df814a1f", "queue-mutation"},
		{keep + " --future", "queue-mutation"},
		{"queue supersede --keep invalid --refresh-target", "queue-mutation"},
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

func TestStatusEffectPreservesRootArgv(t *testing.T) {
	args := []string{"status", "--root", "/example repo", "--active-only", "--json"}
	if got := classifyCIEffect(slices.Clone(args)); got.Effect != "read-only" || !slices.Equal(got.Args, args) {
		t.Fatal(got)
	}
}
