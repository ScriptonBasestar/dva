package cli

import (
	"errors"
	"regexp"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

var seedSelector = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z0-9_-]+)*$`)

// The catalog pair opts into shorthand. Dataset writes require a dedicated
// interaction so the profile runner cannot silently select its default.
func seedRunArgs(args []string, c *config.Config) ([]string, error) {
	if len(args) < 2 || args[0] != "seed" || c == nil || c.Interaction["seed-list"] == nil || c.Interaction["seed-plan"] == nil {
		return args, nil
	}
	if seed := c.Interaction["seed"]; seed != nil && args[1] != "--dataset" && seed.Subcommands[args[1]] != nil {
		return args, nil
	}
	name, rest := "seed", args[1:]
	switch rest[0] {
	case "list", "plan":
		name += "-" + rest[0]
		rest = rest[1:]
	case "--dataset":
		name = "seed-dataset"
	case "--", "--help", "-h", "--explain":
		return args, nil
	}
	// Command also contains the first item of a YAML list. List and script
	// runners discard argv, which could silently select the default profile.
	keys := []string{"seed-list", "seed-plan"}
	if name == "seed" || name == "seed-dataset" {
		keys = append(keys, name)
	}
	for _, key := range keys {
		cmd := c.Interaction[key]
		if cmd == nil || strings.TrimSpace(cmd.Command) == "" || cmd.HasMultiCommand() ||
			cmd.HasScript() || cmd.HasScriptFile() || cmd.HasSteps() || cmd.HasHooks() ||
			(key != "seed" && len(cmd.Subcommands) > 0) {
			return nil, errors.New("seed shorthand requires a single command for " + key)
		}
	}
	if name == "seed-list" && len(rest) == 0 {
		return []string{"run", name}, nil
	}
	if name == "seed-plan" && len(rest) == 0 {
		rest = []string{"--profile", "development"}
	}
	if len(rest) == 2 && seedSelector.MatchString(rest[1]) {
		if name == "seed-dataset" {
			return []string{"run", name, "--", rest[1]}, nil
		}
		if name != "seed-list" && (rest[0] == "--profile" || (name == "seed-plan" && rest[0] == "--dataset")) {
			return []string{"run", name, "--", rest[0], rest[1]}, nil
		}
	}
	return nil, errors.New("expected seed list, seed plan [--profile NAME | --dataset ID], seed --profile NAME, or seed --dataset ID")
}
