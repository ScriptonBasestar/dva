package cli

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/ScriptonBasestar/dva/internal/output"
	"github.com/spf13/cobra"
)

const defaultAgentRows = 5

// Manual commands must see the same argv for hook routing, plan selection
// and final dispatch. Never consume an external operand after the terminator.
func wrapAgentFlags(cmd *cobra.Command) {
	run := cmd.RunE
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		// A root flag before the subcommand can be absent from its local argv.
		explicit := hasAgentFlag(os.Args[1:])
		// Detection alone must not claim an external program's --max-rows.
		ownsLimit := llmOutput && (explicit || os.Getenv("DVA_OUTPUT") == "llm")
		filtered, limit, err := manualAgentArgs(args, ownsLimit, explicit)
		if err != nil {
			return err
		}
		if llmOutput {
			output.SetAgentOutput(cmd.CommandPath(), limit)
		}
		return run(cmd, filtered)
	}
}

func hasAgentFlag(args []string) bool {
	for _, arg := range args[:dvaFlagEnd(args)] {
		if name, _, _ := splitFlagToken(arg); name == "--llm" {
			return true
		}
	}
	return false
}

func manualAgentArgs(args []string, enabled, explicit bool) ([]string, int, error) {
	end := dvaFlagEnd(args)
	// Ownership is independent of flag order and final output mode. In
	// particular --json overrides --llm but cannot pass its limit to Docker.
	explicit = explicit || hasAgentFlag(args)
	limit := defaultAgentRows
	filtered := make([]string, 0, len(args))
	for i := 0; i < end; i++ {
		name, value, inline := splitFlagToken(args[i])
		switch {
		case name == "--llm":
			if _, ok := flagBoolValue(value, inline); !ok {
				return nil, 0, fmt.Errorf("invalid boolean value %q for --llm", value)
			}
		case name == "--max-rows" && (enabled || explicit):
			if !enabled {
				return nil, 0, fmt.Errorf("--max-rows requires agent output and a positive row count")
			}
			if !inline {
				i++
				if i >= end {
					return nil, 0, fmt.Errorf("--max-rows requires a positive row count")
				}
				value = args[i]
			}
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 {
				return nil, 0, fmt.Errorf("--max-rows requires a positive row count")
			}
			limit = n
		default:
			filtered = append(filtered, args[i])
		}
	}
	return append(filtered, args[end:]...), limit, nil
}

var llmOutput bool
var agentRows int

// Output preferences are advisory. Never use these markers for authorization.
// An explicit environment setting (including an empty one) overrides detection.
func defaultOutputMode() string {
	if mode, set := os.LookupEnv("DVA_OUTPUT"); set {
		return mode
	}
	if os.Getenv("CODEX_THREAD_ID") != "" || os.Getenv("CLAUDECODE") == "1" {
		return "llm"
	}
	switch strings.ToLower(os.Getenv("AI_AGENT")) {
	case "codex", "claude", "hermes", "opencode", "gemini":
		return "llm"
	}
	return ""
}

// Cobra validates positional arguments after parsing flags but before
// PersistentPreRunE. Use the selected command's flags on that path too.
// Keep the original error if the output selection itself is invalid.
func prepareCommandErrorOutput(cmd *cobra.Command, args []string) {
	if cmd != nil && !cmd.DisableFlagParsing {
		for _, name := range []string{"output", "summary", "full", "compact", "pretty"} {
			if cmd.Flags().Changed(name) {
				if configureAgentOutput(cmd) == nil {
					return
				}
				break
			}
		}
	}
	prepareAgentOutput(args)
}

// Before command selection only format errors. Once Cobra resolves the
// command, use parsed flags so option values aren't mistaken for switches.
func prepareAgentOutput(args []string) {
	jsonOutput, llmOutput = false, false
	applyRootPersistentFlagsFromArgs(args)
	llmOutput = selectAgentMode(llmOutput, jsonOutput, args, defaultOutputMode())
	if llmOutput {
		jsonOutput = true
		output.SetAgentOutput("", defaultAgentRows)
	}
}

func selectAgentMode(llm, full bool, args []string, env string) bool {
	explicit := false
	for _, a := range args[:dvaFlagEnd(args)] {
		name, _, _ := splitFlagToken(a)
		if name == "--json" || name == "--llm" {
			explicit = true
		}
	}
	if explicit {
		return llm && !full
	}
	return env == "llm"
}

func configureAgentOutput(cmd *cobra.Command) error {
	output.SetAgentOutput("", 0)
	if cmd.DisableFlagParsing {
		jsonOutput, llmOutput = false, false
		applyRootPersistentFlagsFromArgs(os.Args[1:])
		llmOutput = selectAgentMode(llmOutput, jsonOutput, os.Args[1:], defaultOutputMode())
	} else {
		// Preserve callers that request full JSON programmatically.
		if jsonOutput || (cmd.Flags().Changed("json") && !cmd.Flags().Changed("llm")) {
			llmOutput = false
		}
	}
	if llmOutput && cmd.Flags().Changed("format") && !cmd.Flags().Changed("llm") {
		llmOutput = false
	}
	compact, err := resolveOutputOptions(cmd)
	if err != nil {
		return err
	}
	if llmOutput {
		jsonOutput = true
		output.SetAgentOutput(cmd.CommandPath(), defaultAgentRows)
	}
	// Query limits are independent of presentation.
	limit := defaultAgentRows
	if f := cmd.Flags().Lookup("max-rows"); f != nil && f.Changed && f == cmd.Root().PersistentFlags().Lookup("max-rows") {
		if !llmOutput || agentRows < 1 {
			return fmt.Errorf("--max-rows requires agent output and a positive row count")
		}
		limit = agentRows
	}
	if llmOutput {
		output.SetAgentOutput(cmd.CommandPath(), limit)
	}
	output.SetCompactJSON(compact)
	return nil
}

// CI still owns the full log on disk. Keep only the failure tail in the
// agent's terminal, even when several parallel steps stream at once.
type agentLog struct {
	mu      sync.Mutex
	tail    []byte
	omitted int
}

func (l *agentLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	const capacity = 4096
	n := len(p)
	if n >= capacity {
		l.omitted += len(l.tail) + n - capacity
		l.tail = append(l.tail[:0], p[n-capacity:]...)
	} else {
		if extra := len(l.tail) + n - capacity; extra > 0 {
			l.omitted += extra
			l.tail = l.tail[:copy(l.tail, l.tail[extra:])]
		}
		l.tail = append(l.tail, p...)
	}
	return n, nil
}
