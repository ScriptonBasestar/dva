package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

func TestLintPhasesPreserveGuardOrderAndFailure(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "VERSION"), "go1.fixture\n")
	write(filepath.Join(bin, "mise"), "#!/bin/sh\ncase \"$1\" in which) exit 0;; exec) shift; shift; exec \"$@\";; esac\nexit 2\n")
	write(filepath.Join(bin, "go"), "#!/bin/sh\ncase \"$1\" in version) echo 'go version go1.fixture fixture/fixture';; env) printf '%s\\n' \"$FAKE_ROOT\";; *) exit 2;; esac\n")
	write(filepath.Join(bin, "golangci-lint"), "#!/bin/sh\necho golangci >> \"$TRACE\"\nexit \"${LINT_RC:-0}\"\n")
	write(filepath.Join(bin, "gopls"), "#!/bin/sh\necho gopls >> \"$TRACE\"\nprintf '%s' \"${GOPLS_FINDING:-}\"\nexit \"${GOPLS_RC:-0}\"\n")
	trace := filepath.Join(dir, "trace")
	run := func(phase, lintRC, goplsRC, finding string) (string, string, error) {
		t.Helper()
		if err := os.WriteFile(trace, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("/bin/sh", filepath.Join(root, "scripts", "ci-lint.sh"), phase)
		cmd.Dir = root
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "FAKE_ROOT=" + dir, "TRACE=" + trace,
			"GOLANGCI_LINT_CACHE=" + filepath.Join(dir, "cache"), "LINT_RC=" + lintRC,
			"GOPLS_RC=" + goplsRC, "GOPLS_FINDING=" + finding}
		out, err := cmd.CombinedOutput()
		steps, readErr := os.ReadFile(trace)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return string(out), string(steps), err
	}
	if out, steps, err := run("all", "0", "0", ""); err != nil || steps != "golangci\ngopls\n" {
		t.Fatalf("all: %q, %q, %v", out, steps, err)
	}
	if _, steps, err := run("preflight", "0", "0", ""); err != nil || steps != "" {
		t.Fatalf("preflight executed analyzers: %q, %v", steps, err)
	}
	if _, steps, err := run("all", "42", "0", ""); err == nil || steps != "golangci\n" {
		t.Fatalf("golangci failure did not stop chain: %q, %v", steps, err)
	}
	if out, _, err := run("gopls", "0", "0", "fixture finding"); err == nil || !strings.Contains(out, "gopls check found issues") {
		t.Fatalf("findings must fail despite tool exit 0: %q, %v", out, err)
	}
	if out, _, err := run("gopls", "0", "23", ""); err == nil || !strings.Contains(out, "could not run (exit 23)") {
		t.Fatalf("tool failure must fail despite empty findings: %q, %v", out, err)
	}
	write(filepath.Join(dir, "VERSION"), "go1.different\n")
	if out, steps, err := run("all", "0", "0", ""); err == nil || steps != "" || !strings.Contains(out, "go and GOROOT disagree") {
		t.Fatalf("pairing mismatch must stop before analyzers: %q, %q, %v", out, steps, err)
	}
}

func TestNativeLintDependencyChainPreservesBothAnalyzers(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "dva.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		CI struct {
			Profiles map[string]struct {
				Timeout time.Duration
				Fresh   bool
				Steps   []struct {
					Timeout time.Duration
					Name    string
					Run     string
					Depends []string `yaml:"depends_on"`
					Reuse   *struct {
						Inputs, Tools, Environment []string
						Unless                     []string      `yaml:"unless_environment"`
						MaxAge                     time.Duration `yaml:"max_age"`
						Scope                      string
					}
				}
			}
		}
	}
	if err := yaml.Unmarshal(b, &d); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dev", "core", "full", "audit"} {
		profile := d.CI.Profiles[name]
		var found bool
		for _, step := range profile.Steps {
			if step.Name != "archcheck" {
				continue
			}
			found = true
			r := step.Reuse
			if r == nil || r.Scope != "" || r.MaxAge != 12*time.Hour ||
				!slices.Contains(r.Tools, "go") || !slices.Contains(r.Environment, "GOFLAGS") ||
				!slices.Contains(r.Unless, "GOWORK") {
				t.Fatalf("%s: invalid archcheck reuse contract: %+v", name, r)
			}
			for _, input := range []string{"cmd", "internal", "tools", "skills", "go.mod", "go.sum", "vendor", "*.go"} {
				if !slices.Contains(r.Inputs, input) {
					t.Errorf("%s: archcheck missing %s", name, input)
				}
			}
		}
		if !found || (name == "audit" && !profile.Fresh) {
			t.Errorf("%s: missing archcheck or lost audit freshness", name)
		}
	}
	// Count even parallel steps serially. A slow analyzer must not consume the
	// race suite's time on a saturated host where nothing overlaps.
	core := d.CI.Profiles["core"]
	var total time.Duration
	for _, step := range core.Steps {
		if step.Timeout <= 0 {
			t.Errorf("core/%s has no time limit", step.Name)
		}
		if step.Name == "test" && step.Timeout < 6*time.Minute {
			t.Error("core/test needs the 5m package timeout plus build overhead")
		}
		total += step.Timeout
	}
	if total+time.Minute > core.Timeout || core.Timeout > 30*time.Minute {
		t.Errorf("core steps %s need orchestration headroom within profile %s (max 30m)", total, core.Timeout)
	}
	for _, profile := range []string{"core", "full", "audit"} {
		steps := d.CI.Profiles[profile].Steps
		depends := map[string][]string{}
		commands := map[string]string{}
		for _, s := range steps {
			depends[s.Name], commands[s.Name] = s.Depends, s.Run
		}
		for name, required := range map[string]string{
			"lint-preflight": "vet", "lint-golangci": "lint-preflight", "lint-gopls": "lint-golangci", "test": "lint-gopls",
		} {
			found := false
			for _, dep := range depends[name] {
				found = found || dep == required
			}
			if !found {
				t.Errorf("%s/%s can bypass %s", profile, name, required)
			}
		}
		if commands["test"] != "make test DVA_PROJECT_CI_RAW_JSON=0 GOTESTFLAGS=" {
			t.Errorf("%s/test must use the shared unit suite with the metrics wrapper: %q", profile, commands["test"])
		}
	}

	for _, fresh := range []string{"0", "1"} {
		cmd := exec.Command("make", "-n", "test", "DVA_PROJECT_CI_RAW_JSON=0", "GOTESTFLAGS=", "DVA_CI_FRESH="+fresh)
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("expand unit test recipe with DVA_CI_FRESH=%s: %v\n%s", fresh, err, out)
		}
		flags := "-timeout 5m -race -cover ./..."
		if fresh == "1" {
			flags = "-count=1 " + flags
		}
		recipe := strings.Join(strings.Fields(string(out)), " ")
		if !strings.Contains(recipe, "go run ./tools/cimetrics run --check unit -- go test -json "+flags) {
			t.Errorf("DVA_CI_FRESH=%s: unit recipe lost race/coverage/fresh test contract: %s", fresh, out)
		}
	}
}
