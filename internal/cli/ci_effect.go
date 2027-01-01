package cli

import (
	"regexp"
	"slices"
	"strings"
	"time"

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
	if (len(args) == 2 || (len(args) == 3 && args[2] == "--json")) && args[0] == "--budget" && budgetEvent(args[1]) {
		return "read-only"
	}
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
		case "list", "summary", "shadow", "show", "explain", "result", "window":
			if queueReadArgs(cmd, tail) {
				return "read-only"
			}
		}
	} else if cmd.Parent() == ciCmd && args[0] == cmd.Name() && slices.Equal(args[1:], tail) {
		switch cmd.Name() {
		case "route":
			if routeIntakeArgs(tail) {
				return "queue-intake"
			}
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
		if len(args) == 4 && args[2] == "--link-user" && queueEffectID.MatchString(args[3]) && args[1] != args[3] && cmd.Flags().Lookup("link-user") != nil {
			return "queue-supersede-pending"
		}
		if len(args) == 3 && args[2] == "--refresh-target" && cmd.Flags().Lookup("refresh-target") != nil {
			return "queue-supersede-refresh"
		}
	}
	return "queue-mutation"
}

// Read display options are checked without parsing live flags or rewriting
// the argv echoed to the caller. Each axis can be selected only once.
type readDisplay map[string]string

var displayAxis = map[string]string{
	"--max-rows": "rows",
	"--json":     "json", "--llm": "preset", "--llm=false": "preset",
	"--summary": "detail", "--full": "detail", "--compact": "layout", "--pretty": "layout",
	"--quiet": "logging", "-q": "logging", "--verbose": "logging",
	"--output": "format", "-o": "format", "--output=json": "format", "-o=json": "format", "-ojson": "format",
}

func (d readDisplay) take(args []string) (int, bool) {
	flag := args[0]
	axis := displayAxis[flag]
	if axis == "" || d[axis] != "" {
		return 0, false
	}
	d[axis] = flag
	if flag == "--max-rows" {
		return 2, len(args) >= 2 && positiveLimit.MatchString(args[1])
	}
	if flag == "--output" || flag == "-o" {
		return 2, len(args) >= 2 && args[1] == "json"
	}
	return 1, true
}

// Queue and receipt IDs/filters must precede the display suffix. Never
// remove options from between a filter and its operand.
func (d readDisplay) valid() bool {
	return d["rows"] == "" || d["detail"] == "--summary" ||
		(d["preset"] == "--llm" && d["detail"] == "" && d["format"] == "" && d["json"] == "")
}

func readSuffix(args []string) ([]string, readDisplay, bool) {
	d := readDisplay{}
	for i, flag := range args {
		if displayAxis[flag] == "" {
			continue
		}
		for rest := args[i:]; len(rest) > 0; {
			n, ok := d.take(rest)
			if !ok {
				return nil, nil, false
			}
			rest = rest[n:]
		}
		return args[:i], d, d.valid()
	}
	return args, d, true
}

var windowDuration = regexp.MustCompile(`^[1-9][0-9]*[smh]$`)

func queueReadArgs(cmd *cobra.Command, args []string) bool {
	args, display, ok := readSuffix(args)
	if !ok {
		return false
	}
	json := (display["json"] != "" || display["format"] != "") && display["detail"] != "--summary"
	switch cmd.Name() {
	case "window":
		if display["layout"] == "--pretty" || display["rows"] != "" || len(args) < 4 ||
			args[0] != "--class" || (args[1] != "heavy" && args[1] != "light") {
			return false
		}
		args = args[2:]
		if len(args) == 4 && args[0] == "--wait-timeout" && windowDuration.MatchString(args[1]) {
			args = args[2:]
		}
		return len(args) == 2 && args[0] == "--execution-timeout" && windowDuration.MatchString(args[1])
	case "summary", "shadow":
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
			case "--followups":
				return len(seen) == 1 && len(args) == 0 && json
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
		var ok bool
		args, _, ok = readSuffix(args)
		if !ok {
			return false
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
	display := readDisplay{}
	for len(args) > 0 {
		key := args[0]
		if displayAxis[key] != "" {
			n, ok := display.take(args)
			if !ok {
				return false
			}
			args = args[n:]
			continue
		}
		args = args[1:]
		if seen[key] {
			return false
		}
		seen[key] = true
		if key == "--timing-summary" && cmd.Name() == "history" {
			continue
		}
		if key == "--fields" && cmd.Name() == "stats" && len(args) > 0 && validStatsFields(args[0]) {
			args = args[1:]
			continue
		}
		if key == "--target-duration" && cmd.Name() == "stats" && len(args) > 0 {
			d, err := time.ParseDuration(args[0])
			if err != nil || d <= 0 {
				return false
			}
			args = args[1:]
			continue
		}
		pattern := receiptValues[key]
		if pattern == nil || len(args) == 0 || !pattern.MatchString(args[0]) || cmd.Flags().Lookup(strings.TrimPrefix(key, "--")) == nil {
			return false
		}
		args = args[1:]
	}
	return display.valid() && (!seen["--root"] || !seen["--repository-local-id"])
}

// Accept reviewed flags only. Never mutate the live Cobra flags or consume
// stdin for --delta. Each --root is one path, even when it contains spaces.
func statusReadArgs(cmd *cobra.Command, args []string) bool {
	var roots []string
	seen := map[string]bool{}
	display := readDisplay{}
	for len(args) > 0 {
		if displayAxis[args[0]] != "" {
			n, ok := display.take(args)
			if !ok {
				return false
			}
			args = args[n:]
			continue
		}
		flag, value, attached := strings.Cut(args[0], "=")
		args = args[1:]
		if !strings.HasPrefix(flag, "--") || cmd.Flags().Lookup(strings.TrimPrefix(flag, "--")) == nil {
			return false
		}
		switch flag {
		case "--active-only", "--delta":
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
	return display.valid() && validateCIStatus(roots, seen["--active-only"], seen["--delta"]) == nil
}
