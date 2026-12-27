package cli

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestSeedRouting(t *testing.T) {
	c := &config.Config{Interaction: map[string]*config.InteractionCommand{
		"seed": {Command: "write", Subcommands: map[string]*config.InteractionCommand{"ui": {Command: "legacy"}}}, "seed-list": {Command: "list"}, "seed-plan": {Command: "plan"},
	}}
	for input, want := range map[string]string{
		"seed": "seed", "seed list": "run seed-list", "seed plan": "run seed-plan -- --profile development",
		"seed plan --dataset demo.one": "run seed-plan -- --dataset demo.one",
		"seed plan --profile demo":     "run seed-plan -- --profile demo",
		"seed --profile demo":          "run seed -- --profile demo",
		"run seed -- anything":         "run seed -- anything", "seed -- legacy": "seed -- legacy",
		"seed list --profile x": "", "seed plan --dataset": "", "seed --dataset x": "",
		"seed plan --profile a --dataset b": "", "seed --profile x;echo": "", "seed plans": "",
	} {
		got, err := seedRunArgs(strings.Fields(input), c)
		if (err != nil) != (want == "") || !slices.Equal(got, strings.Fields(want)) {
			t.Errorf("%s: got %v, %v; want %s", input, got, err, want)
		}
	}
	args := []string{"seed", "plan"}
	c.Interaction["seed"].Subcommands = map[string]*config.InteractionCommand{"plan": {Command: "native"}}
	if got, err := seedRunArgs(args, c); err != nil || !slices.Equal(got, args) {
		t.Fatal(got, err)
	}
	c.Interaction["seed"].Subcommands = nil
	c.Interaction["seed-plan"] = &config.InteractionCommand{Script: "exit 0"}
	if _, err := seedRunArgs(args, c); err == nil {
		t.Fatal("accepted script without argument forwarding")
	}
	delete(c.Interaction, "seed-plan")
	if got, err := seedRunArgs(args, c); err != nil || !slices.Equal(got, args) {
		t.Fatal(got, err)
	}
}

// A one-element sequence has a nonempty Command but drops the selector.
func TestSeedRoutingRejectsCommandLists(t *testing.T) {
	for _, key := range []string{"seed", "seed-list", "seed-plan"} {
		t.Run(key, func(t *testing.T) {
			c := &config.Config{Interaction: map[string]*config.InteractionCommand{
				"seed":      {Command: "write"},
				"seed-list": {Command: "list"},
				"seed-plan": {Command: "plan"},
			}}
			if err := yaml.Unmarshal([]byte(`command: ["./seed"]`), c.Interaction[key]); err != nil {
				t.Fatal(err)
			}
			if _, err := seedRunArgs([]string{"seed", "--profile", "baseline"}, c); err == nil {
				t.Fatal("accepted a command list")
			}
		})
	}
}
