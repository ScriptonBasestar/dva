package cli

import (
	"slices"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// Only the declared text decides whether excerpts are sent. See addDeclared.
func TestTrackerPreviewSendsExcerptsOnlyWhenEverySecretIsKnown(t *testing.T) {
	const step = "synthetic step message"
	for _, tc := range []struct {
		name    string
		step    map[string]string
		yaml    string
		problem string
	}{
		{"only literals", nil, `environment: {API_TOKEN: synthetic-literal, SAMPLE: "$(date) $HOME"}
interaction:
  probe: {run: "true", default_args: "--token=synthetic-argument --verbose"}
`, ""},
		{"a variable passed on", nil, "environment: {API_TOKEN: '${API_TOKEN}'}\n", ""},
		{"another process variable", nil, "environment: {API_TOKEN: $DVA_TEST_SET}\n", ""},
		{"a variable that is not set", nil, "environment: {API_TOKEN: $DVA_TEST_ABSENT}\n", problemReference},
		{"a CI step sets the variable", map[string]string{"B": "synthetic-step"}, "environment: {API_TOKEN: $B}\n", problemReference},
		{"a CI step replaces a process variable", map[string]string{"DVA_TEST_SET": "x"}, "environment: {API_TOKEN: $DVA_TEST_SET}\n", problemReference},
		{"two variables that refer to each other", nil, "environment: {API_TOKEN: $B, B: $API_TOKEN}\n", problemReference},
		{"a reference with a default", nil, "environment: {API_TOKEN: '${API_TOKEN:-synthetic}'}\n", problemReference},
		{"a part of a value", nil, "environment: {API_TOKEN: x$DVA_TEST_SET}\n", problemReference},
		{"a part of a URL", nil, "environment: {SAMPLE: 'https://app:$B@db.example.com'}\n", problemReference},
		{"a URL with a scheme from a variable", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: '${SCHEME}://app:${B}@db.example.com'}\n", problemReference},
		{"a URL with a start from a variable", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: '${BASE}app:${B}@db.example.com'}\n", problemReference},
		{"a URL with a secret parameter from a variable", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: '${BASE}?token=$B'}\n", problemReference},
		{"a secret parameter after a query from a variable", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: '${BASE}&token=$B'}\n", problemReference},
		{"a secret parameter right after a variable", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: '${BASE}token=$B'}\n", problemReference},
		{"a query without a URL", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: 'token=$B'}\n", problemReference},
		{"a parameter with a name from a variable", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: '${BASE}?$NAME=$B'}\n", problemReference},
		{"a parameter with a name in braces", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: '${BASE}?${NAME}=$B'}\n", problemReference},
		{"an ordinary option after a variable", map[string]string{"B": "synthetic-step"}, "environment: {SAMPLE: '$OPTS -Dmode=$B'}\n", ""},
		{"a URL with a host from a variable", map[string]string{"B": "app:synthetic-step@db.example.com"}, "environment: {SAMPLE: 'http://$B/'}\n", problemReference},
		{"a URL without a reference", nil, "environment: {SAMPLE: 'https://db.example.com/?page=2'}\n", ""},
		{"a command in a profile", nil, `environment: {API_TOKEN: synthetic-literal}
environments:
  lab: {environment: {API_TOKEN: $(synthetic-tool show)}}
`, problemReference},
		{"backquotes", nil, "environment: {API_TOKEN: '`synthetic-tool show`'}\n", problemReference},
		{"a link that is declared and not set", nil, `environment: {ARGS: "--token=$B"}
interaction:
  probe: {run: "true", default_args: $ARGS}
  other: {run: "true", environment: {B: synthetic-other}}
`, problemArgument},
		{"a CI step replaces a link", map[string]string{"B": "synthetic-step"}, `environment: {ARGS: "--token=$B", B: synthetic-top}
interaction:
  probe: {run: "true", default_args: $ARGS}
`, problemArgument},
		{"a reference after an equals sign", nil, `interaction:
  probe: {run: "true", default_args: "--set=$PAIRS"}
`, problemArgument},
		{"a reference after a comma", nil, `stack:
  web: {tilt: {args: ["--set=a=b,$PAIRS"]}}
`, problemArgument},
		{"a build argument", nil, `stack:
  web: {runners: {custom: {build: {args: {SAMPLE: $B}}}}}
`, problemArgument},
		{"a command as an argument", nil, `interaction:
  probe: {run: "true", default_args: "$(synthetic-tool args)"}
`, problemArgument},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("API_TOKEN", "synthetic-process")
			t.Setenv("DVA_TEST_SET", "synthetic-set")
			c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+tc.yaml)
			c.CI.Profiles["full"].Steps[0].Environment = tc.step
			run := failedTrackerRun(c.FileDir())
			run.Steps[1].Error = step + " synthetic-process"
			stubTrackerRun(t, run, "", nil)
			out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
			if sent := strings.Contains(out, step); sent != (tc.problem == "") || !strings.Contains(out, tc.problem) {
				t.Errorf("sent = %t, want problem %q:\n%s", sent, tc.problem, out)
			}
			if strings.Contains(out, "synthetic-process") {
				t.Errorf("a secret is not masked:\n%s", out)
			}
		})
	}
}

func TestTrackerSecretsIncludeTheReferencedProcessVariable(t *testing.T) {
	t.Setenv("DVA_TEST_SET", "synthetic-set")
	got := collectTrackerSecrets(trackerTestConfig(t, "", "environment: {API_TOKEN: $DVA_TEST_SET}\n"))
	if got.problem != "" || !slices.Contains(got.values, "synthetic-set") {
		t.Errorf("problem = %q, or the value is missing", got.problem)
	}
}

func TestImportOwnersAreCollectedOnce(t *testing.T) {
	c := &config.Config{Interaction: map[string]*config.InteractionCommand{"probe": {}, "none": nil}}
	if got := withImportOwners([]*config.Config{c, nil, c}); len(got) != 1 || got[0] != c {
		t.Errorf("configs = %d, want the one", len(got))
	}
}
