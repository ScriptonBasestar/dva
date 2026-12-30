package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
)

func init() {
	ciQueueCmd.Long += "\nCI command effects: dva-ci-effect/1"
	registerCommands(ciQueueCmd, outputProtocol, queueClassifyCommand())
}

type queueClassification struct {
	Staged  bool   `json:"staged,omitempty"`
	Base    string `json:"base,omitempty"`
	Schema  string `json:"schema"`
	Kind    string `json:"kind"`
	Profile string `json:"profile"`
	Head    string `json:"head"`
	Purpose string `json:"purpose"`
}

func queueClassifyCommand() *cobra.Command {
	return &cobra.Command{
		Use:                "classify -- <profile> --queue (--head <commit> | --staged) --queue-purpose <purpose>",
		Short:              "Classify a pinned asynchronous CI request as JSON without submitting it",
		Long:               "Parse the CI arguments after -- without loading project settings, checking Git or opening the queue. A successful classification describes the command shape only. Use classify --effect -- <ci arguments> for a dva-ci-effect/1 declaration.",
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
				return cmd.Help()
			}
			if len(args) >= 3 && args[0] == "--effect" && args[1] == "--" {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(classifyCIEffect(args[2:]))
			}
			if len(args) < 2 || args[0] != "--" {
				return errors.New("expected -- followed by CI arguments")
			}
			doc, err := classifyQueueIntake(args[1:])
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(doc)
		},
	}
}

func classifyQueueIntake(args []string) (queueClassification, error) {
	var result queueClassification
	// Resolve the actual command before parsing flags. A subcommand such as
	// queue drain must never be mistaken for a profile.
	route, _, err := ciCmd.Find(args)
	if err != nil || route != ciCmd {
		return result, errors.New("expected a CI profile, not a subcommand")
	}
	var in cirun.IntakeRequest
	var queue, jsonOutput bool
	parser := &cobra.Command{Use: "ci", SilenceErrors: true}
	bindQueueIntakeFlags(parser, &queue, &in.Head, &in.Base, &in.QueuePurpose, &in.QueueSeries, &in.Priority, &in.Rerun)
	parser.Flags().BoolVar(&in.Staged, "staged", false, "Pin staged input")
	parser.Flags().StringVar(&in.Policy, "policy", "", "Staged retention")
	parser.Flags().BoolVar(&jsonOutput, "json", false, "Full JSON output")
	seen := make(map[string]bool)
	for _, arg := range args {
		if arg == "--" {
			return result, errors.New("unexpected second --")
		}
		if strings.HasPrefix(arg, "--") {
			name, _, _ := strings.Cut(arg, "=")
			if seen[name] {
				return result, fmt.Errorf("%s may only be specified once", name)
			}
			seen[name] = true
		}
	}
	if err := parser.ParseFlags(args); err != nil {
		return result, err
	}
	flags := parser.Flags()
	if !queue || flags.NArg() != 1 || !config.IsCIName(flags.Arg(0)) {
		return result, errors.New("expected one profile and --queue")
	}
	for _, name := range []string{"base", "priority", "queue-series"} {
		if flags.Changed(name) && flags.Lookup(name).Value.String() == "" {
			return result, fmt.Errorf("--%s requires a value", name)
		}
	}
	if in.Staged {
		if flags.Changed("head") || (flags.Changed("policy") && in.Policy != "all") {
			return result, errors.New("invalid staged queue flags")
		}
		if err := in.ValidateStagedSyntax(); err != nil {
			return result, err
		}
		return queueClassification{Schema: "dva-ci-classification/1", Kind: "queue-intake", Profile: flags.Arg(0), Staged: true, Base: in.Base, Purpose: in.QueuePurpose}, nil
	}
	if flags.Changed("policy") || flags.Changed("staged") {
		return result, errors.New("unexpected staged queue flags")
	}
	if err := in.ValidatePinnedIntakeSyntax(); err != nil {
		return result, err
	}
	return queueClassification{
		Schema: "dva-ci-classification/1", Kind: "queue-intake",
		Profile: flags.Arg(0), Head: in.Head, Purpose: in.QueuePurpose,
	}, nil
}
