package cilabels

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDevelopChecks(t *testing.T) {
	data, err := os.ReadFile("../../../.github/workflows/develop.yml")
	if err != nil {
		t.Fatal(err)
	}
	var workflow struct {
		On          map[string]struct{ Branches []string }
		Concurrency struct {
			Group  string
			Cancel bool `yaml:"cancel-in-progress"`
		}
		Jobs map[string]struct {
			If       string
			Timeout  int  `yaml:"timeout-minutes"`
			Continue bool `yaml:"continue-on-error"`
			Steps    []struct {
				If, Run, Uses string
				With          map[string]string
				Continue      bool `yaml:"continue-on-error"`
			}
		}
	}
	if err := yaml.Unmarshal(data, &workflow); err != nil {
		t.Fatal(err)
	}
	if len(workflow.On) != 1 || !reflect.DeepEqual(workflow.On["push"].Branches, []string{"dev/**"}) ||
		workflow.Concurrency.Group != "develop-checks-${{ github.ref }}" || !workflow.Concurrency.Cancel {
		t.Fatal("develop checks must follow the latest task push per ref")
	}
	required := map[string][]string{
		"develop-subjects": {"make commit-check", "make doc-check", "go run ./cmd/dva validate"},
		"develop-lint":     {"make fmt-check", "golangci/golangci-lint-action@"},
	}
	if len(workflow.Jobs) != len(required) {
		t.Fatal("unexpected develop jobs")
	}
	for name, checks := range required {
		job, ok := workflow.Jobs[name]
		if !ok || job.If != "" || job.Continue || job.Timeout < 1 || job.Timeout > 10 || len(job.Steps) < 3 ||
			job.Steps[0].Uses != "actions/checkout@v7" || job.Steps[1].Run != "sh scripts/ci-input.sh" {
			t.Fatalf("missing or unsafe develop job %s", name)
		}
		if _, pinned := job.Steps[0].With["ref"]; pinned {
			t.Fatalf("%s overrides the event checkout", name)
		}
		if name == "develop-subjects" && job.Steps[0].With["fetch-depth"] != "0" {
			t.Fatalf("%s needs full history", name)
		}
		var body strings.Builder
		for _, step := range job.Steps {
			if step.Continue || step.If != "" {
				t.Fatalf("%s permits a skipped or failed step", name)
			}
			body.WriteString(step.Run)
			body.WriteByte('\n')
			body.WriteString(step.Uses)
			body.WriteByte('\n')
		}
		for _, forbidden := range []string{"go test", "make test", "affectedtests"} {
			if strings.Contains(body.String(), forbidden) {
				t.Fatalf("%s repeats the post-publication test path: %q", name, forbidden)
			}
		}
		for _, check := range checks {
			if !strings.Contains(body.String(), check) {
				t.Fatalf("%s missing %q", name, check)
			}
		}
	}
}
