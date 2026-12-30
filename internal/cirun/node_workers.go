package cirun

import (
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/resourceadmission"
)

// NodeBudget describes CLI arguments supplied by DVA, not measured concurrency.
// Never copy arbitrary shell tokens or environment values into a receipt.
type NodeBudget struct {
	Runner    string `json:"runner,omitempty"`
	Requested int    `json:"requested_workers,omitempty"`
	Applied   int    `json:"applied_workers,omitempty"`
	Control   string `json:"control"`
}

var simpleNodeCommand = regexp.MustCompile(`^[a-zA-Z0-9_./:@=+,% -]+$`)

// Resolve only literal, single native commands. In particular, "pnpm test"
// is an opaque package script. Wrappers can consume DVA_CI_JOBS explicitly.
func nodeCommand(run string, jobs int) (string, NodeBudget) {
	unknown := NodeBudget{Control: "unknown"}
	if jobs < 1 || !simpleNodeCommand.MatchString(run) {
		return run, unknown
	}
	args := strings.Fields(run)
	start := 0
	if len(args) > 2 && args[0] == "pnpm" && args[1] == "exec" {
		start = 2
	}
	if len(args) <= start {
		return run, unknown
	}
	runner := strings.TrimPrefix(args[start], "./node_modules/.bin/")
	pos := start + 1
	flag, alias := "", ""
	switch runner {
	case "jest":
		flag, alias = "--maxWorkers", "-w"
	case "vitest":
		if pos >= len(args) || args[pos] != "run" {
			return run, unknown
		}
		pos++
		flag = "--maxWorkers"
	case "playwright":
		if pos >= len(args) || args[pos] != "test" {
			return run, unknown
		}
		pos++
		flag, alias = "--workers", "-j"
	case "node":
		if pos >= len(args) || args[pos] != "--test" {
			return run, unknown
		}
		pos++
		flag = "--test-concurrency"
	case "pnpm":
		if pos >= len(args) || (args[pos] != "-r" && args[pos] != "--recursive") {
			return run, unknown
		}
		pos++
		flag = "--workspace-concurrency"
	default:
		return run, unknown
	}
	unknown.Runner = runner
	// Recursive pnpm accepts flags on both sides of "run". Match the
	// complete supported prefix; the remaining script arguments are opaque.
	if runner == "pnpm" {
		match := workspacePrefix.FindStringSubmatch(strings.Join(args[pos:], " "))
		if match == nil {
			return run, unknown
		}
		n := 0
		if match[1] != "" {
			var err error
			n, err = strconv.Atoi(match[1])
			if err != nil || n < 1 {
				return run, unknown
			}
		}
		b := boundedNode(runner, n, jobs)
		if b.Control == "preserved" {
			return run, b
		}
		return strings.Join(args[:pos], " ") + " " + flag + "=" + strconv.Itoa(b.Applied) + " " + match[2], b
	}
	requested, idx, end := 0, -1, -1
	serial := false
	for i := pos; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") {
			continue
		}
		if runner == "jest" && (a == "--runInBand" || a == "-i") || runner == "vitest" && a == "--no-file-parallelism" {
			serial = true
			continue
		}
		if runner == "jest" && (a == "--ci" || a == "--coverage" || a == "--silent") {
			continue
		}
		key, value, eq := strings.Cut(a, "=")
		if key != flag && (alias == "" || key != alias) || idx >= 0 {
			return run, unknown
		}
		idx = i
		if !eq {
			i++
			if i >= len(args) {
				return run, unknown
			}
			value = args[i]
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return run, unknown
		}
		requested, end = n, i+1
	}
	if serial {
		if idx >= 0 {
			return run, unknown
		}
		return run, NodeBudget{Runner: runner, Requested: 1, Applied: 1, Control: "serial"}
	}
	b := boundedNode(runner, requested, jobs)
	if b.Control == "preserved" {
		return run, b
	}
	if idx < 0 {
		idx, end = pos, pos
	}
	bounded := append([]string{}, args[:idx]...)
	bounded = append(bounded, flag+"="+strconv.Itoa(b.Applied))
	return strings.Join(append(bounded, args[end:]...), " "), b
}

var workspacePrefix = regexp.MustCompile(`^(?:--workspace-concurrency(?:=| )([0-9]+) )?((?:run [a-zA-Z0-9_][a-zA-Z0-9_:./-]*|test|build)(?: .*)?)$`)

func boundedNode(runner string, requested, jobs int) NodeBudget {
	b := NodeBudget{Runner: runner, Requested: requested, Applied: jobs, Control: "supplied"}
	if requested > 0 {
		if requested <= jobs {
			b.Applied = requested
			b.Control = "preserved"
			return b
		}
		b.Control = "capped"
	} else {
		// A runner config may already specify one. A CLI default above
		// one could silently raise that limit.
		b.Applied = 1
	}
	return b
}

func nativeBudget(step config.CIStep, inherited []string, jobs int, source string) (string, []string, *WorkerBudget) {
	env := ciEnv(inherited, step.Environment, jobs)
	b := workerBudget(env, step.Environment, inherited, jobs, source)
	run, node := nodeCommand(step.Run, jobs)
	if node.Runner == "" {
		switch runner := step.Environment["DVA_NODE_RUNNER"]; runner {
		case "jest", "vitest", "playwright", "node", "pnpm":
			node.Runner = runner
		}
	}
	if b != nil {
		b.Node = &node
	}
	return run, env, b
}

// A cooperating runner registers a worker by creating an empty PID file in
// this private per-step directory. Failure to observe never affects admission.
func nodeProbe(b *WorkerBudget) resourceadmission.NodeProbe {
	var p resourceadmission.NodeProbe
	if b == nil || b.Node == nil || b.Node.Runner == "" {
		return p
	}
	p.Runner = b.Node.Runner
	p.Limit = b.DVAJobs
	if b.Node.Applied > 0 {
		p.Limit = min(p.Limit, b.Node.Applied)
	}
	p.Directory, _ = os.MkdirTemp("", "dva-node-workers-")
	return p
}

// NodeStepPlan estimates native runner arguments before host admission.
// It deliberately inspects no step or host environment values.
type NodeStepPlan struct {
	Step            string `json:"step"`
	BeforeAdmission int    `json:"jobs_before_admission"`
	NodeBudget
}

func NodeWorkerPlan(profile config.CIProfile) []NodeStepPlan {
	jobs, _ := toolWorkerBudget(profile, availableCPUs())
	var plans []NodeStepPlan
	for _, step := range profile.Steps {
		if step.OCI != nil {
			continue
		}
		_, b := nodeCommand(step.Run, jobs)
		plans = append(plans, NodeStepPlan{Step: step.Name, BeforeAdmission: jobs, NodeBudget: b})
	}
	return plans
}
