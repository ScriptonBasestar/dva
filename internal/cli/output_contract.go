package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/cobra"
)

// Declare output ownership alongside command registration, including aliases
// and commands that must never turn a child stream into a JSON document.
type outputPolicy string

const (
	outputJSONDoc      outputPolicy = "JSON"
	outputJSONLine     outputPolicy = "JSON (single line only)"
	outputYamlDoc      outputPolicy = "JSON or YAML"
	outputListDoc      outputPolicy = "JSON, YAML or table"
	outputTextDoc      outputPolicy = "JSON or text"
	outputRunDoc       outputPolicy = "JSON with --dry-run or --explain, otherwise child output"
	outputProvisionDoc outputPolicy = "JSON with --list, otherwise execution output"
	outputGroup        outputPolicy = "Select a subcommand"
	outputTextOnly     outputPolicy = "Text only"
	outputInteractive  outputPolicy = "Interactive terminal only"
	outputForward      outputPolicy = "Tool arguments and output are passed through"
	outputStream       outputPolicy = "Command stream, no result format selection"
	outputProtocol     outputPolicy = "Dedicated command protocol, no result format selection"
)

const outputKey = "dva.output"

func declareOutput(cmd *cobra.Command, policy outputPolicy) {
	if cmd.Annotations == nil {
		cmd.Annotations = make(map[string]string)
	}
	cmd.Annotations[outputKey] = string(policy)
}

func commandOutput(cmd *cobra.Command) outputPolicy {
	return outputPolicy(cmd.Annotations[outputKey])
}

func registerCommands(parent *cobra.Command, policy outputPolicy, children ...*cobra.Command) {
	for _, child := range children {
		declareOutput(child, policy)
	}
	parent.AddCommand(children...)
}

func (p outputPolicy) supportsJSON() bool {
	switch p {
	case outputJSONDoc, outputJSONLine, outputYamlDoc, outputListDoc, outputTextDoc:
		return true
	case outputRunDoc:
		return dryRun
	case outputProvisionDoc:
		return provisionList
	}
	return false
}

func outputHelp(cmd *cobra.Command) string {
	if policy := commandOutput(cmd); policy != "" {
		return fmt.Sprintf("\nOutput: %s\n", policy)
	}
	return ""
}

// Respect injected writers in embedded commands. CLI documents share the
// common formatter and the single-document error contract.
func writeResult(cmd *cobra.Command, value any) error {
	if cmd.OutOrStdout() == os.Stdout {
		return output.PrintJSON(value)
	}
	return json.NewEncoder(cmd.OutOrStdout()).Encode(value)
}
