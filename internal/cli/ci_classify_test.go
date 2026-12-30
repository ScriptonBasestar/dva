package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestQueueClassifyCommand(t *testing.T) {
	head := strings.Repeat("a", 40)
	base := strings.Repeat("b", 40)
	args := []string{"queue", "classify", "--", "full", "--queue", "--head", head,
		"--base", base, "--queue-purpose", "optional", "--queue-series", "batch.1",
		"--priority", "high", "--json"}
	cmd, rest, err := ciCmd.Find(args)
	if err != nil || cmd.Name() != "classify" {
		t.Fatalf("resolve classifier: %v", err)
	}
	var out bytes.Buffer
	cmd.SetOut(&out)
	t.Cleanup(func() { cmd.SetOut(nil) })
	if err := cmd.RunE(cmd, rest); err != nil {
		t.Fatal(err)
	}
	var got queueClassification
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := queueClassification{Schema: "dva-ci-classification/1", Kind: "queue-intake", Profile: "full", Head: head, Purpose: "optional"}
	if got != want {
		t.Fatalf("classification = %+v, want %+v", got, want)
	}
}

func TestClassifyQueueIntakeNeverAcceptsExecution(t *testing.T) {
	head := strings.Repeat("a", 64)
	pinned := []string{"full", "--queue", "--head", head, "--queue-purpose", "required"}
	if _, err := classifyQueueIntake(pinned); err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{
		{"--wait", "1m"}, {"--queue=false"}, {"--queue-purpose", "optional"},
		{"--priority", "invalid"}, {"--priority="}, {"--base", head[:40]},
		{"--queue-series", "unsafe"}, {"--fresh"}, {"--executor", "worker"},
		{"--policy", "all"}, {"--", "run"}, {"--step", "test"}, {"--debug"},
	} {
		if _, err := classifyQueueIntake(append(pinned, extra...)); err == nil {
			t.Errorf("accepted %q", extra)
		}
	}
	for _, args := range [][]string{
		{"full", "--queue", "--head", head}, {"full", "--queue", "--queue-purpose", "required"},
		{"full", "--head", head, "--queue-purpose", "required"}, {"full", "--queue", "--head", "HEAD", "--queue-purpose", "user"},
		{"queue", "drain"}, {"status"}, {"run", "full"}, {"full"},
	} {
		if _, err := classifyQueueIntake(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestClassifyStagedQueue(t *testing.T) {
	base := strings.Repeat("a", 40)
	args := []string{"check", "--queue", "--staged", "--queue-purpose", "required", "--base", base}
	got, err := classifyQueueIntake(args)
	if err != nil || !got.Staged || got.Head != "" || got.Base != base || ciEffectKind(args) != "queue-intake" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, extra := range [][]string{{"--head", base}, {"--executor", "worker"}, {"--wait", "1m"}, {"--queue-series", "x"}, {"--policy", "latest-pending"}, {"--staged"}} {
		if _, err := classifyQueueIntake(append(args, extra...)); err == nil {
			t.Errorf("accepted %q", extra)
		}
	}
	if _, err := classifyQueueIntake([]string{"full", "--queue", "--staged", "--queue-purpose", "optional"}); err == nil {
		t.Error("accepted optional")
	}
}
