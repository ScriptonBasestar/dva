package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var quietOutput, verboseOutput bool

func registerOutputOptions(root *cobra.Command) {
	f := root.PersistentFlags()
	f.StringArrayP("output", "o", nil, "Result format (json, or text/table/yaml where supported)")
	f.Bool("summary", false, "Select summary JSON (ci history retains its timing summary)")
	f.Bool("full", false, "Select full JSON including all available fields")
	f.Bool("compact", false, "Write JSON on one line without changing detail")
	f.Bool("pretty", false, "Indent JSON without changing detail")
	f.BoolVarP(&quietOutput, "quiet", "q", false, "Suppress informational logs, keep warnings and errors")
	// -v is already an alias for version.
	f.BoolVar(&verboseOutput, "verbose", false, "Enable diagnostic logging on stderr")
}

// A passthrough command bypasses Cobra parsing. Reject new root options before
// its name instead of leaking them to the child. The child's own flags and
// everything after the terminator still belong to the child.
func checkOutputPrefix(args []string) error {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" || !strings.HasPrefix(arg, "-") {
			break
		}
		name, _, inline := splitFlagToken(arg)
		switch name {
		case "--limit":
			if !inline {
				i++
			}
		case "--output", "--summary", "--full", "--pretty", "--compact", "--quiet", "--verbose":
			return fmt.Errorf("%s requires a DVA-owned output command", name)
		default:
			if strings.HasPrefix(arg, "-o") || strings.HasPrefix(arg, "-q") {
				return fmt.Errorf("%s requires a DVA-owned output command", arg[:2])
			}
		}
	}
	return nil
}

func resolveOutputOptions(cmd *cobra.Command) (bool, error) {
	if cmd.DisableFlagParsing {
		return llmOutput, checkOutputPrefix(os.Args[1:])
	}
	if quietOutput && (verboseOutput || debug) {
		return false, fmt.Errorf("--quiet conflicts with --verbose and --debug")
	}
	f := cmd.Flags()
	enabled := func(name string) bool {
		flag := f.Lookup(name)
		return flag != nil && flag == cmd.Root().PersistentFlags().Lookup(name) && flag.Value.String() == "true"
	}
	summary, full := enabled("summary"), enabled("full")
	compact, pretty := enabled("compact"), enabled("pretty")
	if !summary && !full && !compact && !pretty && !f.Changed("output") {
		return llmOutput, nil
	}
	if summary && full {
		return false, fmt.Errorf("choose either --summary or --full")
	}
	if compact && pretty {
		return false, fmt.Errorf("choose either --compact or --pretty")
	}
	formats, err := f.GetStringArray("output")
	if err != nil {
		return false, err
	}
	format := "json"
	if len(formats) > 0 {
		format = formats[0]
		for _, other := range formats[1:] {
			if other != format {
				return false, fmt.Errorf("conflicting --output formats")
			}
		}
	}
	if f.Changed("format") && f.Lookup("format").Value.String() != format {
		return false, fmt.Errorf("--format conflicts with requested output")
	}
	path := cmd.CommandPath()
	explicitLLM := f.Changed("llm") && llmOutput
	if format != "json" {
		if jsonOutput || explicitLLM || summary || full || pretty || compact {
			return false, fmt.Errorf("JSON options conflict with --output %s", format)
		}
		llmOutput = false
		switch {
		case format == "yaml" && (path == "dva manifest" || path == "dva ls" || path == "dva config show"),
			format == "table" && path == "dva ls":
			return false, f.Set("format", format)
		case format == "text" && (path == "dva version" || path == "dva show"):
			return false, nil
		default:
			return false, fmt.Errorf("%s does not support --output %q", path, format)
		}
	}
	switch path {
	case "dva manifest", "dva ls", "dva show", "dva version", "dva status", "dva doctor",
		"dva config show", "dva config validate", "dva ci", "dva ci run", "dva ci history",
		"dva ci stats", "dva ci show", "dva ci compare", "dva ci status", "dva ci logs",
		"dva resource status", "dva resource recover":
	default:
		if !strings.HasPrefix(path, "dva skill ") && !strings.HasPrefix(path, "dva ci queue ") {
			return false, fmt.Errorf("%s does not support JSON output options", path)
		}
	}
	if path == "dva ci queue window" && pretty {
		return false, fmt.Errorf("queue window requires single-line JSON")
	}
	// A new explicit switch replaces automatic agent detection. Explicit
	// --llm still supplies defaults unless --json or -o json wins.
	preset := explicitLLM && !jsonOutput && len(formats) == 0
	jsonOutput = true
	llmOutput = summary || (preset && !full)
	return compact || (preset && !pretty), nil
}
