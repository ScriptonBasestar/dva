package cli

import (
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/cobra"
)

// A positive read-only result is a declaration about this exact argv, not
// authorization or evidence that the requested object exists.
type ciEffect struct {
	Schema string   `json:"schema"`
	Effect string   `json:"effect"`
	Args   []string `json:"args"`
}

func classifyCIEffect(args []string) ciEffect {
	return ciEffect{"dva-ci-effect/1", ciEffectKind(args), args}
}

func ciEffectKind(args []string) string {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return "unknown"
	}
	cmd, tail, err := ciCmd.Find(args)
	if err != nil {
		return "unknown"
	}
	if cmd == ciCmd {
		if _, err := classifyQueueIntake(args); err == nil {
			return "queue-intake"
		}
		if slices.Contains(args, "--queue") {
			return "unknown"
		}
		return "execution"
	}
	// Require canonical leading command words. Never run handlers, validators
	// that read the environment, or ParseFlags on the live command.
	if cmd.Parent() == ciQueueCmd && len(args) >= 2 && args[0] == "queue" && args[1] == cmd.Name() && slices.Equal(args[2:], tail) {
		switch cmd.Name() {
		case "supersede":
			return supersedeEffect(cmd, tail)
		case "cancel", "clear", "prune":
			return "queue-mutation"
		case "drain":
			return "execution"
		case "list", "summary", "show", "explain", "result":
			if queueReadArgs(cmd, tail) {
				return "read-only"
			}
		}
	} else if cmd.Parent() == ciCmd && args[0] == cmd.Name() && slices.Equal(args[1:], tail) {
		switch cmd.Name() {
		case "run", "retry-failed":
			return "execution"
		case "status":
			if statusReadArgs(cmd, tail) {
				return "read-only"
			}
		case "history", "stats", "show", "compare", "logs":
			if receiptReadArgs(cmd, tail) {
				return "read-only"
			}
		}
	}
	return "unknown"
}

var queueFilterValue = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,95}$`)
var queueEffectID = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}$`)
var positiveLimit = regexp.MustCompile(`^[1-9][0-9]*$`)

// Only canonical pending-only requests receive a narrower effect. New flags
// must be reviewed here before consumers can grant them the same permission.
func supersedeEffect(cmd *cobra.Command, args []string) string {
	if len(args) > 0 && args[len(args)-1] == "--json" {
		args = args[:len(args)-1]
	}
	if len(args) >= 2 && args[0] == "--keep" && queueEffectID.MatchString(args[1]) && cmd.Flags().Lookup("keep") != nil {
		if len(args) == 2 {
			return "queue-supersede-pending"
		}
		if len(args) == 3 && args[2] == "--refresh-target" && cmd.Flags().Lookup("refresh-target") != nil {
			return "queue-supersede-refresh"
		}
	}
	return "queue-mutation"
}

func queueReadArgs(cmd *cobra.Command, args []string) bool {
	json := len(args) > 0 && args[len(args)-1] == "--json"
	if json {
		args = args[:len(args)-1]
	} else if n := len(args); n >= 3 && ((args[n-3] == "--llm" && args[n-2] == "--limit" && positiveLimit.MatchString(args[n-1])) || (args[n-3] == "--limit" && positiveLimit.MatchString(args[n-2]) && args[n-1] == "--llm")) {
		args = args[:n-3]
	} else if n > 0 && args[n-1] == "--llm" {
		args = args[:n-1]
	}
	switch cmd.Name() {
	case "summary":
		return len(args) == 0
	case "list":
		seen := map[string]bool{}
		filtered := false
		for len(args) > 0 {
			key := args[0]
			args = args[1:]
			if seen[key] || cmd.Flags().Lookup(strings.TrimPrefix(key, "--")) == nil {
				return false
			}
			seen[key] = true
			switch key {
			case "--consolidation":
				return len(seen) == 1 && len(args) == 0
			case "--all", "--sources", "--review":
			case "--runtime", "--host", "--task", "--profile", "--repository":
				if len(args) == 0 || !queueFilterValue.MatchString(args[0]) {
					return false
				}
				filtered = true
				args = args[1:]
			default:
				return false
			}
		}
		return (!filtered || seen["--sources"]) && (!seen["--sources"] || !seen["--review"])
	default:
		if len(args) < 1 || !queueEffectID.MatchString(args[0]) {
			return false
		}
		if cmd.Name() == "result" && len(args) == 3 && args[1] == "--require-standard-pass" {
			return validSHA256(args[2])
		}
		return len(args) == 1 || len(args) == 2 && ((cmd.Name() == "show" && json && args[1] == "--with-binding") || (cmd.Name() == "result" && (args[1] == "--diagnostics" || args[1] == "--standard")))
	}
}

var receiptEffectID = regexp.MustCompile(`^[0-9a-f]{8,32}$`)
var receiptValues = map[string]*regexp.Regexp{
	"--root":                regexp.MustCompile(`^/[A-Za-z0-9_./-]+$`),
	"--profile":             regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`),
	"--repository-local-id": regexp.MustCompile(`^(current|[0-9a-f]{64})$`),
	"--limit":               positiveLimit,
	"--since":               regexp.MustCompile(`^[1-9][0-9]*[hd]$`),
	"--status":              regexp.MustCompile(`^(succeeded|failed|timed_out|canceled|running|waiting)$`),
}

func receiptReadArgs(cmd *cobra.Command, args []string) bool {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		return true
	}
	if cmd.Name() != "history" && cmd.Name() != "stats" {
		if len(args) > 0 && args[len(args)-1] == "--json" {
			args = args[:len(args)-1]
		}
		if len(args) != 1 && cmd.Name() != "compare" || cmd.Name() == "compare" && len(args) != 2 {
			return false
		}
		for _, id := range args {
			if !receiptEffectID.MatchString(id) || cmd.Name() == "logs" && len(id) != 32 {
				return false
			}
		}
		return true
	}
	seen := map[string]bool{}
	for len(args) > 0 {
		key := args[0]
		args = args[1:]
		if seen[key] {
			return false
		}
		seen[key] = true
		if key == "--json" || key == "--summary" && cmd.Name() == "history" {
			continue
		}
		pattern := receiptValues[key]
		if pattern == nil || len(args) == 0 || !pattern.MatchString(args[0]) || cmd.Flags().Lookup(strings.TrimPrefix(key, "--")) == nil {
			return false
		}
		args = args[1:]
	}
	return !seen["--root"] || !seen["--repository-local-id"]
}

// Accept reviewed flags only. Never mutate the live Cobra flags or consume
// stdin for --delta. Each --root is one path, even when it contains spaces.
func statusReadArgs(cmd *cobra.Command, args []string) bool {
	var roots []string
	seen := map[string]bool{}
	for len(args) > 0 {
		flag, value, attached := strings.Cut(args[0], "=")
		args = args[1:]
		if !strings.HasPrefix(flag, "--") || (flag != "--json" && cmd.Flags().Lookup(strings.TrimPrefix(flag, "--")) == nil) {
			return false
		}
		switch flag {
		case "--json", "--active-only", "--delta":
			if attached || seen[flag] {
				return false
			}
			seen[flag] = true
		case "--root":
			if !attached {
				if len(args) == 0 {
					return false
				}
				value, args = args[0], args[1:]
			}
			roots = append(roots, value)
		default:
			return false
		}
	}
	return validateCIStatus(roots, seen["--active-only"], seen["--delta"]) == nil
}
