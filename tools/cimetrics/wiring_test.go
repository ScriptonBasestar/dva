package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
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
	write(filepath.Join(bin, "mise"), `#!/bin/sh
if [ "$MISE_AUTO_INSTALL" != false ]; then
    echo unexpected-auto-install >> "$TRACE"
    exit 1
fi
case "$1" in which) exit 0;; exec) shift; shift; exec "$@";; esac
exit 2
`)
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
		cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "FAKE_ROOT=" + dir, "TRACE=" + trace, "MISE_AUTO_INSTALL=true",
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
	cfg, _, err := config.ValidateConfigBytes(b)
	if err != nil {
		t.Fatal(err)
	}
	resolve := func(name string) config.CIProfile {
		t.Helper()
		profile, err := cfg.ResolveCIProfile(name)
		if err != nil {
			t.Fatal(err)
		}
		return profile
	}
	duration := func(value string) time.Duration {
		t.Helper()
		parsed, err := time.ParseDuration(value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	// These are alternatives for the same scope, never sequential PR gates.
	for scope, legacy := range map[string]string{"quick": "commit", "static": "dev"} {
		current, compat := resolve(scope), resolve(legacy)
		if !reflect.DeepEqual(current.Steps, compat.Steps) || current.Timeout != compat.Timeout ||
			!reflect.DeepEqual(current.Admission, compat.Admission) {
			t.Errorf("%s no longer matches %s", scope, legacy)
		}
	}
	integrate, affected := resolve("integrate"), resolve("affected")
	fullProfile := resolve("full")
	if fullProfile.QueueBaseIndependent == nil || !*fullProfile.QueueBaseIndependent {
		t.Fatal("full must cover the complete suite independently of the comparison base")
	}
	for _, candidate := range []config.CIProfile{integrate, affected} {
		if candidate.QueueBaseIndependent != nil && *candidate.QueueBaseIndependent {
			t.Fatal("change-selected tests must preserve comparison bases")
		}
	}
	if !affected.QueueOnly || !affected.QueueBaseRequired || affected.Admission == nil {
		t.Fatal("affected must use asynchronous admission with a comparison commit")
	}
	for _, name := range []string{"dev", "commit", "integrate", "full"} {
		if resolve(name).QueueOnly {
			t.Errorf("%s must remain available to its direct callers", name)
		}
	}
	if !integrate.Fresh || integrate.Purpose != "integration" || len(integrate.Steps) != 1 ||
		len(affected.Steps) != 1 || integrate.Steps[0].Name != "affected-test" ||
		integrate.Steps[0].Run != affected.Steps[0].Run || !strings.Contains(integrate.Steps[0].Run, "DVA_BASE") {
		t.Fatal("integrate must run fresh affected tests against the supplied base")
	}
	for name, candidate := range map[string]config.CIProfile{"integrate": integrate, "affected": affected} {
		if duration(candidate.Timeout) < 6*time.Minute {
			t.Errorf("%s needs the 5m package timeout plus build overhead", name)
		}
		if env := candidate.Steps[0].Environment; env["GOMAXPROCS"] != "2" || env["GOFLAGS"] != "-p=2" {
			t.Errorf("%s must run a full selection with two Go workers, got %v", name, env)
		}
	}
	for _, name := range []string{"dev", "core", "full", "audit"} {
		profile := resolve(name)
		var found, foundVet bool
		for _, step := range profile.Steps {
			if name == "dev" && (step.Name == "vet" || step.Name == "build" || step.Name == "ci-helper-tests") {
				t.Errorf("dev: %s belongs to hosted CI", step.Name)
			}
			if step.Name == "vet" {
				foundVet = true
				r := step.Reuse
				if r == nil || !slices.Contains(r.Tools, "go") || duration(r.MaxAge) != 12*time.Hour {
					t.Fatalf("%s: invalid vet reuse contract: %+v", name, r)
				}
				if r.Scope != "" || r.IncludeIgnored || step.Run != "go vet ./..." {
					t.Fatalf("%s: changed isolated vet contract: %+v", name, step)
				}
			}
			if step.Name != "archcheck" {
				continue
			}
			found = true
			r := step.Reuse
			if r == nil || r.Scope != "" || duration(r.MaxAge) != 12*time.Hour ||
				!slices.Contains(r.Tools, "go") || !slices.Contains(r.Environment, "GOFLAGS") ||
				!slices.Contains(r.UnlessEnvironment, "GOWORK") {
				t.Fatalf("%s: invalid archcheck reuse contract: %+v", name, r)
			}
			for _, input := range []string{"cmd", "internal", "tools", "skills", "go.mod", "go.sum", "vendor", "*.go"} {
				if !slices.Contains(r.Inputs, input) {
					t.Errorf("%s: archcheck missing %s", name, input)
				}
			}
		}
		if !found || (name != "dev" && !foundVet) || (name == "audit" && !profile.Fresh) {
			t.Errorf("%s: missing vet/archcheck or lost audit freshness", name)
		}
	}
	// Managed feedback waits for capacity before starting its execution clock.
	for name, execution := range map[string]time.Duration{"dev": 20 * time.Second, "commit": 10 * time.Second} {
		p := resolve(name)
		if p.Admission == nil || duration(p.Admission.WaitTimeout) != 10*time.Second {
			t.Errorf("%s needs a separate ten-second admission window", name)
		}
		if duration(p.Timeout) != execution {
			t.Errorf("%s execution budget = %s, want %s", name, p.Timeout, execution)
		}
	}
	for _, name := range []string{"quick", "commit"} {
		p := resolve(name)
		if duration(p.Timeout) != 10*time.Second || duration(p.WarnAfter) != 7*time.Second ||
			len(p.Steps) != 1 || duration(p.Steps[0].Timeout) != 10*time.Second {
			t.Errorf("%s must warn at 7s and bound the integrity step and profile to 10s", name)
		}
	}
	// Count even parallel steps serially. A slow analyzer must not consume the
	// race suite's time on a saturated host where nothing overlaps.
	core := resolve("core")
	var total time.Duration
	for _, step := range core.Steps {
		limit := duration(step.Timeout)
		if limit <= 0 {
			t.Errorf("core/%s has no time limit", step.Name)
		}
		if step.Name == "test" && limit < 6*time.Minute {
			t.Error("core/test needs the 5m package timeout plus build overhead")
		}
		total += limit
	}
	budget := duration(core.Timeout)
	if total+time.Minute > budget || budget > 30*time.Minute {
		t.Errorf("core steps %s need orchestration headroom within profile %s (max 30m)", total, budget)
	}
	for _, profile := range []string{"core", "full", "audit"} {
		steps := resolve(profile).Steps
		depends := map[string][]string{}
		commands := map[string]string{}
		for _, s := range steps {
			depends[s.Name], commands[s.Name] = s.DependsOn, s.Run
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

func TestAffectedCommandHonorsFresh(t *testing.T) {
	data, err := os.ReadFile("../../dva.yml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := config.ValidateConfigBytes(data)
	if err != nil {
		t.Fatal(err)
	}
	// Capture both invocations without running Go or accessing a checkout.
	const stub = `go() {
        case "$2" in
            ./tools/affectedtests) test "$3" = --base && test "$4" = origin/develop || return 1
                printf '%s\n' ./cmd/dva ./internal/config ;;
            ./tools/cimetrics) printf '%s\n' "$@" ;;
            *) return 1 ;;
        esac
    }
`
	for _, tc := range []struct{ profile, fresh, flag string }{
		{"affected", "0", ""},
		{"affected", "1", "-count=1\n"},
		{"integrate", "1", "-count=1\n"},
	} {
		profile, err := cfg.ResolveCIProfile(tc.profile)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", "-c", stub+profile.Steps[0].Run)
		cmd.Env = []string{"DVA_BASE=origin/develop", "DVA_CI_FRESH=" + tc.fresh}
		got, err := cmd.CombinedOutput()
		want := "run\n./tools/cimetrics\nrun\n--check\ndev-test\n--\ngo\ntest\n-json\n-timeout\n5m\n" + tc.flag + "./cmd/dva\n./internal/config\n"
		if err != nil || string(got) != want {
			t.Errorf("%s fresh=%s: got %q, %v; want %q", tc.profile, tc.fresh, got, err, want)
		}
	}
}
