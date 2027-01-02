package cilabels

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestCIEventRoutingAndCheckoutIdentity(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "..", ".github", "workflows", "ci.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On map[string]struct {
			Branches []string `yaml:"branches"`
			Paths    []string `yaml:"paths"`
			Ignored  []string `yaml:"paths-ignore"`
			Types    []string `yaml:"types"`
		} `yaml:"on"`
		Concurrency struct {
			Group  string `yaml:"group"`
			Cancel string `yaml:"cancel-in-progress"`
		} `yaml:"concurrency"`
		Jobs map[string]struct {
			If              string   `yaml:"if"`
			ContinueOnError any      `yaml:"continue-on-error"`
			Needs           []string `yaml:"needs"`
			TimeoutMinutes  int      `yaml:"timeout-minutes"`
			RunsOn          any      `yaml:"runs-on"`
			Strategy        struct {
				FailFast *bool               `yaml:"fail-fast"`
				Matrix   map[string][]string `yaml:"matrix"`
			} `yaml:"strategy"`
			Steps []struct {
				ContinueOnError bool              `yaml:"continue-on-error"`
				TimeoutMinutes  int               `yaml:"timeout-minutes"`
				Name            string            `yaml:"name"`
				Uses            string            `yaml:"uses"`
				Run             string            `yaml:"run"`
				If              string            `yaml:"if"`
				With            map[string]any    `yaml:"with"`
				Env             map[string]string `yaml:"env"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	if len(workflow.On) != 4 || !reflect.DeepEqual(workflow.On["push"].Branches, []string{"master", "develop", "ci/full/**"}) ||
		!reflect.DeepEqual(workflow.On["pull_request"].Branches, []string{"master", "develop"}) ||
		!reflect.DeepEqual(workflow.On["merge_group"].Types, []string{"checks_requested"}) {
		t.Fatalf("unexpected event triggers: %+v", workflow.On)
	}
	if _, ok := workflow.On["workflow_dispatch"]; !ok {
		t.Fatal("manual trigger missing")
	}
	// Only docs and settings skip the push run. The list starts from every path, so
	// a new path keeps the run, and files that Go tests read come back at the end.
	wantPaths := []string{
		"**", "!*.md", "!docs/**", "!decisions/**", "!tasks/**", "!monitors/**", "!reports/**",
		"!dva.yml", "!ce-tasks.yaml", "!.ce/*.yaml", "!.claude/**", "!.agents/**", "!.agent-access.yaml",
		"!.gz-git.yaml", "!.editorconfig", "!.gitignore", "!.golangci.yml", "!engineering.json",
		"CHANGELOG.md", "USAGE.md", "docs/42-migration-and-compatibility.md", "docs/64-plan-scoped-interaction-hooks.md",
	}
	if !reflect.DeepEqual(workflow.On["push"].Paths, wantPaths) {
		t.Fatalf("unexpected push paths: %q", workflow.On["push"].Paths)
	}
	for event, on := range workflow.On {
		if len(on.Ignored) != 0 || (event != "push" && len(on.Paths) != 0) {
			t.Fatalf("%s filters paths; a required check would stay pending", event)
		}
	}
	// push and manual runs share one group per ref; develop/master pushes keep
	// the running check and coalesce, every other run cancels (ISSUE-634).
	if workflow.Concurrency.Group != "${{ (github.event_name == 'push' || github.event_name == 'workflow_dispatch') && format('ci-ref-{0}', github.ref) || format('ci-{0}-{1}', github.event_name, github.ref) }}" ||
		workflow.Concurrency.Cancel != "${{ !(github.event_name == 'push' && (github.ref == 'refs/heads/develop' || github.ref == 'refs/heads/master')) }}" {
		t.Fatalf("unexpected concurrency: %+v", workflow.Concurrency)
	}
	want := []string{"unit-test", "integration", "test", "commit-subjects", "lint", "config-env-platform", "goreleaser-snapshot"}
	checks := map[string][]string{
		"unit-test":           {"Test", "Preserve test progress", "Summarize test metrics", "Preserve test metrics"},
		"integration":         {"Record develop push inputs", "Documentation", "Build", "Skill Installer Dogfood", "Integration Test", "Preserve integration progress", "Summarize integration metrics", "Preserve integration metrics", "Vet"},
		"commit-subjects":     {"Commit Subjects"},
		"lint":                {"Format", "Lint", "Install gopls", "gopls check"},
		"config-env-platform": {"Unit suite", "Install cosign", "Install verified sops and age", "Verify the pinned toolchain resolves", "Integration Test"},
		"goreleaser-snapshot": {"GoReleaser snapshot"},
	}
	if len(workflow.Jobs) != len(want)+1 {
		t.Fatalf("unexpected jobs: %+v", workflow.Jobs)
	}
	// A job-level continue-on-error reports a failed job to needs as a success.
	for name, job := range workflow.Jobs {
		if job.ContinueOnError != nil {
			t.Fatalf("%s must not hide its failure from the aggregate checks", name)
		}
		// GitHub defaults fail-fast to true, so a matrix must turn it off explicitly.
		if len(job.Strategy.Matrix) > 0 && (job.Strategy.FailFast == nil || *job.Strategy.FailFast) {
			t.Fatalf("%s must set fail-fast: false", name)
		}
	}
	// test and ci-ok are required checks that aggregate other jobs. Each must run
	// (and fail) when one of them fails, is skipped or its run is cancelled,
	// because GitHub counts a skipped required check as passing.
	for name, needs := range map[string][]string{"test": {"unit-test", "integration"}, "ci-ok": want} {
		gate, ok := workflow.Jobs[name]
		if !ok || gate.If != "always()" || !reflect.DeepEqual(gate.Needs, needs) || gate.RunsOn != "ubuntu-latest" ||
			gate.TimeoutMinutes <= 0 || gate.TimeoutMinutes > 30 || len(gate.Steps) != 1 ||
			gate.Steps[0].ContinueOnError || gate.Steps[0].If != "" ||
			gate.Steps[0].Env["NEEDS"] != "${{ toJSON(needs) }}" ||
			!strings.Contains(gate.Steps[0].Run, `jq -e 'length > 0 and all(.[]; .result == "success")'`) {
			t.Fatalf("%s must require every job it needs to succeed: %+v", name, gate)
		}
	}
	for _, name := range want {
		if name == "test" {
			continue // an aggregate, checked above
		}
		job, ok := workflow.Jobs[name]
		if !ok || job.If != "" || len(job.Needs) != 0 || len(job.Steps) < 4 {
			t.Fatalf("job %s absent, conditional, dependent or incomplete: if=%q needs=%q", name, job.If, job.Needs)
		}
		if name == "unit-test" {
			if run := job.Steps[3]; len(job.Strategy.Matrix) != 1 || len(job.Strategy.Matrix["shard"]) < 2 ||
				run.Env["UNIT_TEST_SHARD"] != "${{ matrix.shard }}" || !strings.Contains(run.Run, "make test --silent") {
				t.Fatalf("unit-test must run one shard per matrix leg: %+v", job)
			}
		}
		if job.TimeoutMinutes <= 0 || job.TimeoutMinutes > 30 {
			t.Fatalf("%s must declare an execution timeout between 1 and 30 minutes, got %d", name, job.TimeoutMinutes)
		}
		if name == "config-env-platform" {
			if job.RunsOn != "${{ matrix.os }}" ||
				!reflect.DeepEqual(job.Strategy.Matrix, map[string][]string{"os": {"ubuntu-latest"}, "sops": {"3.13.1", "latest"}}) {
				t.Fatalf("hosted platform coverage must retain Linux and both SOPS endpoints: %+v", job)
			}
		} else if job.RunsOn != "ubuntu-latest" {
			t.Fatalf("%s requires the Linux hosted runner, got %v", name, job.RunsOn)
		}
		if job.Steps[0].Uses != "actions/checkout@v7" || job.Steps[0].If != "" {
			t.Fatalf("%s does not start with unconditional checkout", name)
		}
		if _, pinned := job.Steps[0].With["ref"]; pinned {
			t.Fatalf("%s overrides the event checkout", name)
		}
		if job.Steps[1].Run != "sh scripts/ci-input.sh" || job.Steps[1].If != "" {
			t.Fatalf("%s does not verify event SHA after checkout", name)
		}
		if name == "unit-test" || name == "integration" || name == "commit-subjects" {
			if job.Steps[0].With["fetch-depth"] != 0 {
				t.Fatalf("%s must fetch full history", name)
			}
		}
		var names []string
		for _, step := range job.Steps {
			auxiliary := strings.HasPrefix(step.Name, "Summarize ") || step.Name == "Preserve test metrics" || step.Name == "Preserve integration metrics"
			if step.ContinueOnError && !auxiliary {
				t.Fatalf("%s weakened a required step: %s", name, step.Name)
			}
			if auxiliary && (!step.ContinueOnError || step.If != "always()" || step.TimeoutMinutes != 1) {
				t.Fatalf("%s auxiliary summary must run on failure without becoming a gate", step.Name)
			}
			if step.Name != "" {
				names = append(names, step.Name)
			}
			if name == "integration" && step.Name == "Record develop push inputs" {
				if step.If != "github.event_name == 'push' && github.ref == 'refs/heads/develop'" ||
					step.Env["BASE"] != "${{ github.event.before }}" || step.Env["AFTER"] != "${{ github.event.after }}" {
					t.Fatalf("develop inputs must come from the published push: %+v", step)
				}
				for _, check := range []string{`"$AFTER" == "$GITHUB_SHA"`, `git merge-base --is-ancestor "$BASE" "$GITHUB_SHA"`, `--report-selection --base "$BASE"`, `test -n "$selected"`} {
					if !strings.Contains(step.Run, check) {
						t.Fatalf("develop input verification missing %q", check)
					}
				}
				if strings.Contains(step.Run, "origin/develop") || strings.Contains(step.Run, "go test") {
					t.Fatal("develop selection must use the event base and leave execution to the full suite")
				}
				continue
			}
			if step.If != "" && step.If != "always()" && step.If != "matrix.sops == 'latest'" {
				t.Fatalf("%s has unexpected step condition %q", name, step.If)
			}
		}
		if !reflect.DeepEqual(names, checks[name]) {
			t.Fatalf("%s named steps changed: %q", name, names)
		}
	}
}

func TestCIInputScriptChecksActualGitCommit(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "scripts", "ci-input.sh")
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s: %v", args, out, err)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-qm", "fixture")
	sha := git("rev-parse", "HEAD")
	run := func(extra ...string) ([]byte, error) {
		cmd := exec.Command("sh", script)
		cmd.Dir = dir
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, extra...)
		return cmd.CombinedOutput()
	}
	valid := []string{"GITHUB_SHA=" + sha, "GITHUB_REF=refs/heads/merge-queue", "GITHUB_EVENT_NAME=merge_group"}
	out, err := run(valid...)
	if err != nil || !strings.Contains(string(out), sha) || !strings.Contains(string(out), "merge_group") {
		t.Fatalf("matching SHA: %s %v", out, err)
	}
	out, err = run("GITHUB_SHA=bad", valid[1], valid[2])
	if err == nil || !strings.Contains(string(out), "does not match") {
		t.Fatalf("mismatched SHA: %s %v", out, err)
	}
	for missing := range valid {
		var args []string
		for i, value := range valid {
			if i != missing {
				args = append(args, value)
			}
		}
		if out, err := run(args...); err == nil || !strings.Contains(string(out), "required") {
			t.Errorf("missing input %d: %s %v", missing, out, err)
		}
	}
}
