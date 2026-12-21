package flowgen

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplaceBlockUpdatesEveryMatchingMarker(t *testing.T) {
	content := strings.Join([]string{
		"instruction: |",
		"  <!-- AUTOGEN:rules:start -->",
		"  stale",
		"  <!-- AUTOGEN:rules:end -->",
		"  retry: |",
		"    <!-- AUTOGEN:rules:start -->",
		"    stale again",
		"    <!-- AUTOGEN:rules:end -->",
	}, "\n")

	rendered, err := replaceBlock(content, "rules", "first line\n\nsecond line")
	if err != nil {
		t.Fatalf("replaceBlock() error = %v", err)
	}
	if strings.Count(rendered, "first line") != 2 || strings.Count(rendered, "second line") != 2 {
		t.Fatalf("replaceBlock() did not update every marker:\n%s", rendered)
	}
	if strings.Contains(rendered, "  \n") {
		t.Fatalf("replaceBlock() left trailing whitespace on a blank line:\n%s", rendered)
	}
}

func TestReplaceBlockRequiresMarker(t *testing.T) {
	if _, err := replaceBlock("instruction: |\n  no marker", "rules", "body"); err == nil {
		t.Fatal("replaceBlock() error = nil, want missing marker error")
	}
}

func TestGenerateValidatesBeforeWritingAndCombinesMarkers(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	original := "<!-- AUTOGEN:a:start -->\nold A\n<!-- AUTOGEN:a:end -->\n<!-- AUTOGEN:b:start -->\nold B\n<!-- AUTOGEN:b:end -->\n"
	flow := write("flow.yaml", original)
	specs := []injection{{flow, "a", write("one", "new A\n")}, {flow, "missing", write("two", "new B\n")}}
	assertFlow := func(want string) {
		t.Helper()
		got, err := os.ReadFile(flow)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("flow = %q, want %q", got, want)
		}
	}
	if err := generate(specs); err == nil {
		t.Fatal("accepted missing marker")
	}
	assertFlow(original)
	specs[1].marker = "b"
	if err := generate(specs); err != nil {
		t.Fatal(err)
	}
	assertFlow(strings.ReplaceAll(original, "old ", "new "))
}
