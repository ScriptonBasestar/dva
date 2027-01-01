package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// The variable names below are not secret names, so a value is found only through its argument.
func TestTrackerSecretsFollowTheScopeOfEachArgument(t *testing.T) {
	for _, tc := range []struct {
		name, yaml   string
		want, reject []string
		problem      string
	}{
		{"a command overrides a variable of the config", `environment: {DVA_TEST_SCOPE_A: synthetic-top}
interaction:
  probe: {run: "true", default_args: '--token=$DVA_TEST_SCOPE_A', environment: {DVA_TEST_SCOPE_A: synthetic-command}}
  other: {run: "true", environment: {DVA_TEST_SCOPE_B: synthetic-unrelated}}
`, []string{"synthetic-top", "synthetic-command"}, []string{"synthetic-unrelated"}, ""},
		{"a subcommand overrides a variable of its parent", `interaction:
  probe:
    run: "true"
    default_args: '--token=x-$DVA_TEST_SCOPE_A'
    environment: {DVA_TEST_SCOPE_A: synthetic-parent}
    subcommands:
      child: {run: "true", environment: {DVA_TEST_SCOPE_A: synthetic-child}}
`, []string{"x-synthetic-parent", "x-synthetic-child"}, nil, ""},
		{"a stack entry adds its variables", `environment: {DVA_TEST_SCOPE_A: synthetic-top}
environments:
  lab: {environment: {DVA_TEST_SCOPE_B: synthetic-profile}}
stack:
  web:
    vars: {DVA_TEST_SCOPE_A: synthetic-entry}
    tilt: {args: ["--token=x-$DVA_TEST_SCOPE_A", "--api-key=x-$DVA_TEST_SCOPE_B"]}
`, []string{"x-synthetic-top", "x-synthetic-entry", "x-synthetic-profile"}, nil, problemReference},
		{"a stack entry sees the exports of an earlier one", `stack:
  first:
    order: 1
    exports: {DVA_TEST_SCOPE_A: synthetic-export}
    tilt: {}
  second:
    order: 2
    tilt: {args: ["--token=x-$DVA_TEST_SCOPE_A"]}
`, []string{"x-synthetic-export"}, nil, problemReference},
		{"a plan adds its variables to every declared runner", `stack:
  web:
    default_runner: tilt
    runners:
      tilt: {}
      skaffold: {args: ["--token=x-$DVA_TEST_SCOPE_A"]}
plans:
  dev:
    vars: {DVA_TEST_SCOPE_A: synthetic-plan}
    entries: [{name: web, runner: skaffold}]
`, []string{"x-synthetic-plan"}, nil, problemReference},
		{"a CI step sets a variable for the command it runs", `environment: {DVA_TEST_SCOPE_A: synthetic-top}
interaction:
  probe: {run: "true", default_args: '--token=$DVA_TEST_SCOPE_A'}
ci:
  profiles:
    full:
      steps: [{name: unit, run: "true", environment: {DVA_TEST_SCOPE_A: synthetic-step}}]
`, []string{"synthetic-top", "synthetic-step"}, nil, ""},
		{"a plan without the variable of another plan", `stack:
  web: {tilt: {args: ["--token=x-$DVA_TEST_SCOPE_A"]}}
plans:
  dev: {vars: {DVA_TEST_SCOPE_A: synthetic-dev}, entries: [{name: web}]}
  prod: {entries: [{name: web}]}
`, []string{"x-synthetic-dev"}, nil, problemReference},
		{"a profile replaces a static value with a command", `environment: {DVA_TEST_SCOPE_A: synthetic-top}
environments:
  lab: {environment: {DVA_TEST_SCOPE_A: "$(synthetic-tool show)"}}
interaction:
  probe: {run: "true", default_args: '--token=$DVA_TEST_SCOPE_A'}
`, []string{"synthetic-top"}, nil, problemReference},
		{"a CI step replaces a link behind an argument", `environment:
  DVA_TEST_SCOPE_ARGS: '--token=$DVA_TEST_SCOPE_A'
  DVA_TEST_SCOPE_A: synthetic-top
interaction:
  probe: {run: "true", default_args: '$DVA_TEST_SCOPE_ARGS'}
ci:
  profiles:
    full:
      steps: [{name: unit, run: "true", environment: {DVA_TEST_SCOPE_A: synthetic-step}}]
`, []string{"synthetic-top", "synthetic-step"}, nil, problemReference},
		{"a CI step replaces all arguments", `environment: {DVA_TEST_SCOPE_ARGS: --verbose}
interaction:
  probe: {run: "true", default_args: '$DVA_TEST_SCOPE_ARGS'}
ci:
  profiles:
    full:
      steps: [{name: unit, run: "true", environment: {DVA_TEST_SCOPE_ARGS: "--token=synthetic-step"}}]
`, []string{"synthetic-step"}, []string{"--verbose"}, ""},
		{"a chain that is the same everywhere", `environment:
  DVA_TEST_SCOPE_ARGS: '--token=$DVA_TEST_SCOPE_A'
  DVA_TEST_SCOPE_A: synthetic-top
interaction:
  probe: {run: "true", default_args: '$DVA_TEST_SCOPE_ARGS'}
`, []string{"synthetic-top"}, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := collectTrackerSecrets(trackerTestConfig(t, "", tc.yaml))
			if got.problem != tc.problem {
				t.Errorf("problem = %q, want %q", got.problem, tc.problem)
			}
			for _, want := range tc.want {
				if !slices.Contains(got.values, want) {
					t.Errorf("%s is missing", want)
				}
			}
			for _, reject := range tc.reject {
				if slices.Contains(got.values, reject) {
					t.Errorf("%s was taken for a secret", reject)
				}
			}
		})
	}
}

func TestUnresolvedSecretArgumentMakesTheSecretsIncomplete(t *testing.T) {
	for args, want := range map[string]string{
		"--token=$DVA_TEST_SCOPE_ABSENT":                                 problemReference,
		"--token=x-${DVA_TEST_SCOPE_ABSENT}":                             problemReference,
		"--token=$(synthetic-command)":                                   problemReference,
		"--token=`synthetic-command x`":                                  problemReference,
		"--token=$1":                                                     problemReference,
		"--token=${DVA_TEST_SCOPE_PRICE:?no value}":                      problemReference,
		"--upstream=https://app:$DVA_TEST_SCOPE_ABSENT@db.example.com":   problemReference,
		"--upstream=https://app:$(synthetic-command x)@db.example.com":   problemReference,
		"--upstream=https://h.example.com/?token=$DVA_TEST_SCOPE_ABSENT": problemReference,
		"--token=$DVA_TEST_SCOPE_NESTED":                                 problemReference,
		"--token=${DVA_TEST_SCOPE_ABSENT:-fallback}":                     "",
		"--token=$DVA_TEST_SCOPE_PRICE":                                  "",
		"--path=$DVA_TEST_SCOPE_ABSENT":                                  "",
	} {
		c := trackerTestConfig(t, "", `environment:
  DVA_TEST_SCOPE_NESTED: 'x$DVA_TEST_SCOPE_ABSENT'
  DVA_TEST_SCOPE_PRICE: 'synthetic$'
interaction:
  probe: {run: "true", default_args: '`+args+`'}
`)
		if got := collectTrackerSecrets(c).problem; got != want {
			t.Errorf("%s: problem = %q, want %q", args, got, want)
		}
	}
}

func TestCollectingSecretsLeavesTheConfigAsItIs(t *testing.T) {
	c := trackerTestConfig(t, "", `environment: {DVA_TEST_SCOPE_A: synthetic-top}
interaction:
  probe: {run: "true", default_args: '--token=$DVA_TEST_SCOPE_A', environment: {DVA_TEST_SCOPE_A: synthetic-command}}
`)
	collectTrackerSecrets(c)
	if got := c.Environment["DVA_TEST_SCOPE_A"]; got != "synthetic-top" {
		t.Errorf("the config now holds %q", got)
	}
	if got := newOwnedConfigEnvironment(c).env.Vars["DVA_TEST_SCOPE_A"]; got != "synthetic-top" {
		t.Errorf("the environment now holds %q", got)
	}
}

func TestTrackerPreviewWithholdsExcerptsWhenASecretArgumentIsUnresolved(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+`interaction:
  probe: {run: "true", default_args: '--token=$DVA_TEST_SCOPE_ABSENT'}
`)
	run := failedTrackerRun(c.FileDir())
	run.Steps[1].Error = "synthetic step message"
	stubTrackerRun(t, run, "", nil)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if !strings.Contains(out, problemReference) || strings.Contains(out, "synthetic step message") {
		t.Errorf("excerpts were not withheld:\n%s", out)
	}
}

func TestImportOwnersAreCollectedOnce(t *testing.T) {
	c := &config.Config{Interaction: map[string]*config.InteractionCommand{"probe": {}, "none": nil}}
	if got := withImportOwners([]*config.Config{c, nil, c}); len(got) != 1 || got[0] != c {
		t.Errorf("configs = %d, want the one", len(got))
	}
}

func TestTrackerPreviewKeepsExcerptsOfAnOrdinaryConfig(t *testing.T) {
	t.Setenv("DVA_TEST_SCOPE_BASE", "/synthetic-base")
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+`environment:
  DVA_TEST_SCOPE_A: synthetic-argument
  DVA_TEST_SCOPE_DIR: '$DVA_TEST_SCOPE_BASE/synthetic'
interaction:
  probe: {run: "true", default_args: '--token=$DVA_TEST_SCOPE_A --path=$DVA_TEST_SCOPE_DIR --since=$(date)'}
  other: {run: "true", default_args: '--verbose $DVA_TEST_SCOPE_DIR', environment: {DVA_TEST_SCOPE_B: '$(date)'}}
stack:
  web: {vars: {DVA_TEST_SCOPE_C: synthetic-entry}, tilt: {args: ["--port=$DVA_TEST_SCOPE_ABSENT"]}}
`)
	run := failedTrackerRun(c.FileDir())
	run.Steps[1].Error = "synthetic step message with synthetic-argument"
	stubTrackerRun(t, run, "", nil)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if !strings.Contains(out, "synthetic step message") || strings.Contains(out, "synthetic-argument") {
		t.Errorf("the excerpt is missing or not masked:\n%s", out)
	}
}
