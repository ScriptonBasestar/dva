package config

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func declaredEnvironment(c *Config) map[string]string {
	got := map[string]string{}
	c.VisitDeclaredEnvironment(strings.Clone, func(name, value string) { got[name] = value })
	return got
}

func TestVisitDeclaredEnvironmentCoversEveryCILocation(t *testing.T) {
	step := func(name string) CIStep {
		return CIStep{
			Environment: map[string]string{name: "step"},
			OCI:         &CIOCI{Environment: map[string]string{name + "_OCI": "oci"}},
			Reuse:       &CIReuse{Environment: []string{"NAME_ONLY"}},
		}
	}
	profile := func(name string) *CIProfile {
		return &CIProfile{Steps: []CIStep{step(name)}, SelectionSteps: []CIStep{step(name + "_SELECT")}}
	}
	got := declaredEnvironment(&Config{CI: &CIConfig{
		Checks: map[string]CIStep{"lint": step("CHECK")},
		Dev:    profile("DEV"), Commit: profile("COMMIT"), Integrate: profile("INTEGRATE"), Full: profile("FULL"),
		Profiles: map[string]CIProfile{"extra": *profile("EXTRA")},
	}})
	want := map[string]string{"CHECK": "step", "CHECK_OCI": "oci"}
	for _, name := range []string{"DEV", "COMMIT", "INTEGRATE", "FULL", "EXTRA"} {
		for _, location := range []string{name, name + "_SELECT"} {
			want[location], want[location+"_OCI"] = "step", "oci"
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("visited %v\nwant %v", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}

func TestVisitDeclaredEnvironmentCoversTheRestOfTheConfig(t *testing.T) {
	got := declaredEnvironment(&Config{
		Vars:        map[string]string{"ROOT_VAR": "1"},
		Environment: map[string]string{"ROOT_ENV": "2"},
		Interaction: map[string]*InteractionCommand{"env": {Environment: map[string]string{"COMMAND": "3"}}, "none": nil},
		Stack: map[string]*LifecycleEntry{"api": {
			Vars: map[string]string{"ENTRY": "4"},
			Runners: map[string]any{
				"native": map[string]any{"run": "serve", "env": map[string]any{"RUNNER": "5", "PORT": 6}},
				"docker": map[string]any{"env": []any{"LISTED=a=b", "NAME_ONLY"}},
			},
		}},
		Plans:   map[string]*PlanConfig{"dev": {Vars: map[string]string{"PLAN": "7"}}},
		Sites:   map[string]*SiteConfig{"lab": {Vars: map[string]string{"SITE": "8"}}},
		Compare: map[string]*CompareConfig{"pair": {Variants: map[string]string{"env": "not-a-variable"}}},
	})
	want := map[string]string{
		"ROOT_VAR": "1", "ROOT_ENV": "2", "COMMAND": "3", "ENTRY": "4", "RUNNER": "5", "PORT": "6",
		"LISTED": "a=b", "PLAN": "7", "SITE": "8",
	}
	if !maps.Equal(got, want) {
		t.Errorf("visited %v, want %v", got, want)
	}
	(*Config)(nil).VisitDeclaredEnvironment(strings.Clone, func(string, string) { t.Error("a nil config declares nothing") })
}

func TestVisitDeclaredEnvironmentSplitsArgumentsLikeTheRunner(t *testing.T) {
	for _, tc := range []struct {
		name, args string
		want       []string
		complete   bool
	}{
		{"quoted value", `--token "synthetic one two"`, []string{"token=synthetic one two"}, true},
		{"quote inside an option", `--token='synthetic one'`, []string{"token=synthetic one"}, true},
		{"line break", "--a b\n--token=synthetic", []string{"token=synthetic"}, true},
		{"quote without an end", `--token "synthetic one`, []string{"token=synthetic one"}, false},
		{"nested pair", "--env=API_TOKEN=synthetic --build-arg=NPM_TOKEN=second", []string{"API_TOKEN=synthetic", "NPM_TOKEN=second"}, true},
		{"nested pair after a space", "--env API_TOKEN=synthetic", []string{"API_TOKEN=synthetic"}, true},
		{"comma list", "--set=a=b,c.password=d", []string{"a=b", "c.password=d"}, true},
		{"comma list after a space", "--set a=b,c.password=d", []string{"a=b", "c.password=d"}, true},
		{"comma in a value", "--env=TOKEN=one,two", []string{"TOKEN=one", "TOKEN=one,two"}, true},
		{"comma in a later value", `--set=a=b,password=c\,d,e=f`, []string{`password=c\,d`, "password=c,d", "e=f"}, true},
		{"escaped comma before an equals sign", `--set=password=c\,d=e`, []string{`password=c\,d=e`, "password=c,d=e"}, true},
		{"escaped comma in a later pair", `--set=a=b,password=c\,d=e,f=g`, []string{`password=c\,d=e`, "password=c,d=e", "f=g"}, true},
		{"escaped backslash before a comma", `--set=password=c\\,d=e`, []string{`password=c\`, "d=e"}, true},
		{"escape for a shell", `--token=synthetic\&value1`, []string{"token=synthetic&value1", `token=synthetic\&value1`}, true},
		{"operator of a shell", `--token=synthetic&run;--key=second|cat`, []string{"token=synthetic", "key=second", "token=synthetic&run;--key=second|cat"}, true},
		{"quotes lost before a shell", `--token "synthetic-one synthetic-two"`, []string{"token=synthetic-one", "token=synthetic-one synthetic-two"}, true},
		{"command in an argument", `-c "tool --api-token synthetic"`, []string{"api-token=synthetic"}, true},
		{"assignment in an argument", `-c "export API_TOKEN=synthetic && run"`, []string{"API_TOKEN=synthetic"}, true},
		{"assignment beside an operator", `-c "API_TOKEN=synthetic&&run"`, []string{"API_TOKEN=synthetic"}, true},
		{"command in a command", `-c "sh -c 'tool --api-token synthetic'"`, []string{"api-token=synthetic"}, true},
		{"operator in quotes", `--note "a (b)" --token=synthetic`, []string{"note=a (b)", "token=synthetic"}, true},
		{"quote without an end in an argument", `-c "tool --api-token 'synthetic"`, []string{"api-token=synthetic"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			c := &Config{Interaction: map[string]*InteractionCommand{"probe": {DefaultArgs: tc.args}}}
			complete := c.VisitDeclaredEnvironment(strings.Clone, func(name, value string) { got = append(got, name+"="+value) })
			if complete != tc.complete {
				t.Errorf("complete = %t, want %t", complete, tc.complete)
			}
			for _, want := range tc.want {
				if !slices.Contains(got, want) {
					t.Errorf("%q is missing from %q", want, got)
				}
			}
		})
	}
}

// The plugins of these three stack runners join the list with spaces for a shell.
func TestVisitDeclaredEnvironmentReadsListsAsOneCommand(t *testing.T) {
	for _, runner := range []string{"tilt", "sam", "serverless"} {
		for _, tc := range []struct {
			args     []any
			complete bool
		}{
			{[]any{"--token synthetic-secret-1"}, true},
			{[]any{"--token=synthetic-secret-1 --port=1"}, true},
			{[]any{"--token='synthetic-secret-1", "x'"}, true},
			{[]any{"--token=synthetic-secret-1", "--note='open"}, false},
		} {
			c := &Config{Stack: map[string]*LifecycleEntry{"api": {Runners: map[string]any{runner: map[string]any{"args": tc.args}}}}}
			var got []string
			complete := c.VisitDeclaredEnvironment(strings.Clone, func(name, value string) { got = append(got, name+"="+value) })
			want := "token=synthetic-secret-1"
			if complete != tc.complete || !slices.Contains(got, want) {
				t.Errorf("%s %q: complete = %t, %q is missing from %q", runner, tc.args, complete, want, got)
			}
		}
	}
}

func TestVisitCommandStopsAtItsBounds(t *testing.T) {
	nested := "tool --token synthetic"
	for range maxCommandDepth {
		nested = strconv.Quote("-c " + nested)
	}
	for name, text := range map[string]string{
		"depth":  nested,
		"length": strings.Repeat("x", maxCommandBytes+1),
		"values": "--set=" + strings.Repeat(`a=b\,`, 10_000),
	} {
		size := 0
		if visitCommand(text, nil, strings.Clone, func(name, value string) { size += len(name) + len(value) }) {
			t.Errorf("%s: a command past the bound was taken for complete", name)
		}
		if size > maxCommandBytes {
			t.Errorf("%s: %d bytes were passed on", name, size)
		}
	}
}

func TestVisitDeclaredEnvironmentReadsArgumentsAndLongForms(t *testing.T) {
	got := declaredEnvironment(&Config{
		Interaction: map[string]*InteractionCommand{"probe": {DefaultArgs: "--first-token 'one' --second-token=two"}},
		Jobs: map[string]JobConfig{"build": {
			SecretTargets: []string{"NOT_A=value"},
			Inputs:        map[string]JobInput{"JOB_INPUT": {Default: "three"}},
		}},
		Stack: map[string]*LifecycleEntry{"api": {Runners: map[string]any{
			"listed": map[string]any{"args": []any{"-e", "FOURTH=four", "--fifth", "five", "last"}},
			"mapped": map[string]any{"args": map[string]any{"SIXTH": "six"}},
			"nested": map[string]any{"env": map[string]any{"SEVENTH": map[string]any{"value": "seven", "note": "n"}}},
			"named":  map[string]any{"env": []any{map[string]any{"name": "EIGHTH", "value": "eight"}}},
		}}},
	})
	want := map[string]string{
		"first-token": "one", "second-token": "two", "JOB_INPUT": "three", "e": "FOURTH=four", "FOURTH": "four",
		"fifth": "five", "SIXTH": "six", "SEVENTH": "seven", "EIGHTH": "eight",
	}
	if !maps.Equal(got, want) {
		t.Errorf("visited %v, want %v", got, want)
	}
}
