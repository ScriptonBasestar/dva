package cli

import (
	"errors"
	"regexp"

	"github.com/ScriptonBasestar/dva/internal/config"
)

var seedSelector = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z0-9_-]+)*$`)

// The pair of catalog interactions opts into shorthand. Leave explicit run,
// native subcommands and projects with unrelated seed commands alone.
func seedRunArgs(args []string, c *config.Config) ([]string, error) {
	if len(args) < 2 || args[0] != "seed" || c == nil || c.Interaction["seed-list"] == nil || c.Interaction["seed-plan"] == nil {
		return args, nil
	}
	if seed := c.Interaction["seed"]; seed != nil && seed.Subcommands[args[1]] != nil {
		return args, nil
	}
	name, rest := "seed", args[1:]
	switch rest[0] {
	case "list", "plan":
		name += "-" + rest[0]
		rest = rest[1:]
	case "--", "--help", "-h", "--explain":
		return args, nil
	}
	cmd := c.Interaction[name]
	if cmd == nil || cmd.Command == "" || (name != "seed" && len(cmd.Subcommands) > 0) {
		return nil, errors.New("seed shorthand requires a single command for " + name)
	}
	if name == "seed-list" && len(rest) == 0 {
		return []string{"run", name}, nil
	}
	if name == "seed-plan" && len(rest) == 0 {
		rest = []string{"--profile", "development"}
	}
	if name != "seed-list" && len(rest) == 2 && (rest[0] == "--profile" || (name == "seed-plan" && rest[0] == "--dataset")) && seedSelector.MatchString(rest[1]) {
		return []string{"run", name, "--", rest[0], rest[1]}, nil
	}
	return nil, errors.New("expected seed list, seed plan [--profile NAME | --dataset ID], or seed --profile NAME")
}
