package main

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBindingToolBareGrep(t *testing.T) {
	res := portabilityFixture(t, "- [ ] lookup | verify: `n=$(grep -c x file); [ \"$n\" -eq 1 ]`\n")
	if res.OK || res.WrappedToolBindings != 1 || res.BareToolBindings != 1 || !containsAny(res.PortabilityDetail, "bare wrapped tool(s): grep") {
		t.Fatalf("wrapped/bare tools = %d/%d, detail=%v, ok=%v", res.WrappedToolBindings, res.BareToolBindings, res.PortabilityDetail, res.OK)
	}
}

func TestBindingToolBareFind(t *testing.T) {
	res := portabilityFixture(t, "- [ ] lookup | verify: `gopls check $(find cmd -name '*.go')`\n")
	if res.OK || res.WrappedToolBindings != 1 || res.BareToolBindings != 1 || !containsAny(res.PortabilityDetail, "bare wrapped tool(s): find") {
		t.Fatalf("wrapped/bare tools = %d/%d, detail=%v, ok=%v", res.WrappedToolBindings, res.BareToolBindings, res.PortabilityDetail, res.OK)
	}
}

func TestBindingToolAbsoluteForms(t *testing.T) {
	res := portabilityFixture(t, "- [ ] lookup | verify: `/usr/bin/find . -type f | /usr/bin/grep -q x`\n")
	if res.WrappedToolBindings != 1 || res.BareToolBindings != 0 {
		t.Fatalf("absolute tools produced wrapped/bare=%d/%d: %v", res.WrappedToolBindings, res.BareToolBindings, res.PortabilityDetail)
	}
}

func TestBindingToolPopulation(t *testing.T) {
	body := strings.Join([]string{
		"```sh",
		"- [ ] fenced | verify: `grep x file`",
		"```",
		"- [ ] prose before span | verify: human preface `grep x file` — measured",
		"- [ ] annotation | verify: `/usr/bin/grep x file` — original `grep x file`",
		"- [ ] error annotation | verify: `/usr/bin/find .` — output `find: |: unknown primary or operator`",
	}, "\n")
	res := portabilityFixture(t, body)
	if res.WrappedToolBindings != 3 || res.BareToolBindings != 1 {
		t.Fatalf("wrapped/bare tools = %d/%d, want 3/1; detail=%v", res.WrappedToolBindings, res.BareToolBindings, res.PortabilityDetail)
	}
}

func TestBindingToolShellCommandWords(t *testing.T) {
	for _, tt := range []struct {
		name string
		span string
		want int
	}{
		{"pipeline", `printf x | grep x file`, 1},
		{"double quoted substitution", `printf '%s' "$(grep x file)"`, 1},
		{"double quoted command", `"grep" x file`, 1},
		{"single quoted command", `'grep' x file`, 1},
		{"partly quoted command", `g"re"p x file`, 1},
		{"escaped command", `\grep x file`, 1},
		{"combined leading redirection", `</dev/null grep x file`, 1},
		{"separate leading redirection", `< /dev/null grep x file`, 1},
		{"zsh noglob prefix", `noglob grep x file`, 1},
		{"plain argv", `printf '%s' grep find`, 0},
		{"quoted pattern", `/usr/bin/grep 'grep find' file`, 0},
		{"quoted absolute command", `"/usr/bin/grep" x file`, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := portabilityFixture(t, "- [ ] shell | verify: `"+tt.span+"`\n")
			if res.BareToolBindings != tt.want {
				t.Fatalf("bare tools = %d, want %d; wrapped=%d detail=%v", res.BareToolBindings, tt.want, res.WrappedToolBindings, res.PortabilityDetail)
			}
			if tt.want == 0 && strings.Contains(tt.span, "/usr/bin/grep") && res.WrappedToolBindings != 1 {
				t.Fatalf("quoted/argument absolute form wrapped=%d, want 1", res.WrappedToolBindings)
			}
		})
	}
}

// TestBindingToolCommandBuiltin covers the POSIX command builtin: `command grep`
// and `command -p grep` run the tool without function or alias lookup, so they
// count as wrapped-tool bindings that are not bare; `command -v`/`-V` only look
// a name up and invoke nothing.
func TestBindingToolCommandBuiltin(t *testing.T) {
	for _, tt := range []struct {
		name          string
		span          string
		wrapped, bare int
	}{
		{"command grep", `command grep x f`, 1, 0},
		{"substitution", `n=$(command grep -c x f)`, 1, 0},
		{"pipeline find", `a | command find . -name x`, 1, 0},
		{"default PATH option", `command -p grep x f`, 1, 0},
		{"end of options", `command -- grep x f`, 1, 0},
		{"lookup -v", `command -v grep`, 0, 0},
		{"lookup -V", `command -V find`, 0, 0},
		{"lookup combined with -p", `command -pv grep`, 0, 0},
		{"after bang", `! command grep -q x f`, 1, 0},
		{"after if", `if command grep -q x f; then echo y; fi`, 1, 0},
		{"after and", `true && command grep -q x f`, 1, 0},
		{"quoted builtin", `"command" grep x f`, 1, 0},
		{"absolute operand", `command /usr/bin/grep x f`, 1, 0},
		{"lookup then bare", `command -v grep >/dev/null && grep x f`, 1, 1},
		{"unknown option", `command -x grep x f`, 1, 1},
		{"later bare in pipeline", `command grep x f | grep y`, 1, 1},
		{"substitution operand", `command $(grep -l x f)`, 1, 1},
		{"builtin does not leak past separator", `command true; grep x f`, 1, 1},
		{"argument named command", `printf command; grep x f`, 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			res := portabilityFixture(t, "- [ ] shell | verify: `"+tt.span+"`\n")
			if res.WrappedToolBindings != tt.wrapped || res.BareToolBindings != tt.bare {
				t.Fatalf("wrapped/bare tools = %d/%d, want %d/%d; detail=%v", res.WrappedToolBindings, res.BareToolBindings, tt.wrapped, tt.bare, res.PortabilityDetail)
			}
			if tt.bare > 0 && !containsAny(res.PortabilityDetail, "command grep") {
				t.Fatalf("bare finding does not recommend the command builtin: %v", res.PortabilityDetail)
			}
		})
	}
}

func TestBindingToolHumanForms(t *testing.T) {
	res := portabilityFixture(t, strings.Join([]string{
		"- [ ] normal human | verify: human — inspect `grep x file`",
		"- [ ] malformed human | verify: `human — inspect $(grep x file)`",
	}, "\n"))
	if res.WrappedToolBindings != 1 || res.BareToolBindings != 1 {
		t.Fatalf("wrapped/bare tools = %d/%d, want 1/1; detail=%v", res.WrappedToolBindings, res.BareToolBindings, res.PortabilityDetail)
	}
}

func TestBindingToolSweepsRealCorpus(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "..", "..")
	inv, err := LoadInventory(root)
	if err != nil {
		t.Fatalf("inventory: %v", err)
	}
	res := Check(CheckInput{Root: root, Inventory: inv})
	// Reach is proven by the tasks/ bodies this loop swept, not by wrapped tools: after the 2026-11-20
	// board clearing the live zones need not hold any absolute-path tool binding.
	if res.TaskBodiesSwept < 1 {
		t.Errorf("task_bodies_swept=%d, want at least 1 — binding sweep no longer reaches the task corpus", res.TaskBodiesSwept)
	}
	if res.BareToolBindings > 0 {
		t.Errorf("bare_tool_bindings=%d:\n  %s", res.BareToolBindings, strings.Join(res.PortabilityDetail, "\n  "))
	}
}
