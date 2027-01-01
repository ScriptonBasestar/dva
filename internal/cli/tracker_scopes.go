package cli

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/lifecycle"
	"github.com/ScriptonBasestar/dva/internal/runner"
)

// commandArguments identifies the arguments of one command. The arguments of a stack tool are
// identified by the pointer to its config.
type commandArguments struct {
	owner *config.Config
	path  string
}

// withImportOwners returns configs followed by the configs that own what these import, without
// repeats. An imported command, plan or provision profile runs in the environment of its owner.
func withImportOwners(configs []*config.Config) []*config.Config {
	var out []*config.Config
	seen := map[*config.Config]bool{}
	for queue := slices.Clone(configs); len(queue) > 0; {
		c := queue[0]
		queue = queue[1:]
		if c == nil || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
		for _, name := range slices.Sorted(maps.Keys(c.Interaction)) {
			queue = append(queue, c.Interaction[name].OwnerConfig(c))
		}
		for _, name := range slices.Sorted(maps.Keys(c.Plans)) {
			queue = append(queue, c.Plans[name].OwnerConfig(c))
		}
		for _, name := range slices.Sorted(maps.Keys(c.Provision.Profiles)) {
			queue = append(queue, c.Provision.ProfileOwner(name, c))
		}
	}
	return out
}

// addScopes adds the variables and the arguments of c again, each in the environment that its
// execution builds. environments holds what each config gives to everything it runs: one
// environment, and one more with the env files that CI leaves out.
//
// An execution merges these on a copy of that environment, in this order:
//   - a command: the environment of its parents and its own as one batch (run.go);
//   - a stack entry without a plan: environments.<name> for --env (applyEnv), the exports of the
//     entries before it, then its vars (Orchestrator.Up);
//   - an entry of a plan: the variables of the plan (resolvePlanRuntime), the exports, then the
//     vars that ResolvePlan gives to the entry.
//
// An argument can run in several scopes, such as with and without --env. Where a variable has no
// value there is nothing to register, so a secret argument makes the list incomplete only when no
// scope resolves it. Values from --var on the command line are not known here.
//
// The work is one reading of the arguments of a command for each environment, and of a stack tool
// for each environment, profile and plan that runs it.
func (s *trackerSecrets) addScopes(c *config.Config, environments map[*config.Config][]*config.Environment) {
	for name, entry := range c.Interaction {
		if entry == nil {
			continue
		}
		owner := entry.OwnerConfig(c)
		// One entry at a time, as Find does: two entries can have a subcommand of the same path.
		tree := runner.NewInteractionTree(map[string]*config.InteractionCommand{name: entry})
		for path, command := range tree.List() {
			for _, base := range environments[owner] {
				env := base.Clone()
				s.mergeVars(env, command.Environment)
				s.addArguments(env, commandArguments{c, path}, &config.InteractionCommand{DefaultArgs: command.DefaultArgs})
			}
		}
	}

	stack := c.SortedStack()
	profiles := []map[string]string{nil}
	for _, profile := range c.Environments {
		profiles = append(profiles, profile.Environment)
	}
	for _, base := range environments[c] {
		for _, profile := range profiles {
			env := base.Clone()
			s.mergeVars(env, profile)
			run := newStackScope(env)
			for i := range stack {
				entry := &stack[i]
				// Every declared runner, since a plan or default_runner can select any of them.
				tools := []any{entry.Tilt, entry.Skaffold, entry.SAM, entry.Serverless}
				for _, tool := range entry.Runners {
					tools = append(tools, tool)
				}
				s.addEntry(run, entry.Vars, entry.Exports, tools...)
			}
		}
	}

	for name := range c.Plans {
		for _, plan := range resolvedPlans(c, name) {
			for _, base := range environments[plan.OwnerConfig(c)] {
				env := base.Clone()
				s.mergeVars(env, plan.EnvVars)
				run := newStackScope(env)
				for i := range plan.Entries {
					entry := &plan.Entries[i]
					s.addEntry(run, entry.Vars, entry.StackEntry.Exports, entry.RunnerConfig)
				}
			}
		}
	}
}

// resolvedPlans returns the plans that running name executes. A plan that does not resolve is left
// out, because it cannot run either.
func resolvedPlans(c *config.Config, name string) []*lifecycle.ExecutionPlan {
	if composition, err := lifecycle.ResolveCompositionPlan(c, name); err == nil {
		plans := make([]*lifecycle.ExecutionPlan, len(composition.Entries))
		for i, entry := range composition.Entries {
			plans[i] = entry.ChildPlan
		}
		return plans
	}
	if plan, err := lifecycle.ResolvePlan(c, name, nil); err == nil {
		return []*lifecycle.ExecutionPlan{plan}
	}
	return nil
}

// stackScope is one walk over the entries of a stack or a plan.
type stackScope struct {
	env *config.Environment
	// exported is env with the exports of the entries before this one. Only up merges them, and
	// only those of the entries that it was asked to start.
	exported *config.Environment
}

func newStackScope(env *config.Environment) *stackScope {
	return &stackScope{env: env, exported: env.Clone()}
}

// addEntry adds vars and the arguments of tools, which can be nil pointers, and then merges
// exports for the entries after this one.
func (s *trackerSecrets) addEntry(run *stackScope, vars, exports map[string]string, tools ...any) {
	for _, base := range []*config.Environment{run.env, run.exported} {
		env := base.Clone()
		s.mergeVars(env, vars)
		for _, tool := range tools {
			// A runner of an unknown name is a plain map. Nothing can run it.
			if reflect.ValueOf(tool).Kind() != reflect.Pointer {
				continue
			}
			s.addArguments(env, tool, tool)
		}
	}
	s.mergeVars(run.exported, exports)
}

// mergeVars merges vars into env and adds the values that they get there.
func (s *trackerSecrets) mergeVars(env *config.Environment, vars map[string]string) {
	env.MergeVars(vars)
	for name := range vars {
		s.addVar(name, env.Vars[name])
	}
}

// addArguments adds the arguments that part holds as env resolves them, and records for key
// whether env resolves every secret in them.
func (s *trackerSecrets) addArguments(env *config.Environment, key, part any) {
	resolved := true
	visit := func(name, value string) {
		// A shell replaces what has no value with nothing.
		plain := strings.ReplaceAll(value, config.UnresolvedMark, "")
		secret := s.addVar(name, plain)
		if plain != value {
			credentials, _ := urlCredentials(value)
			resolved = resolved && !secret && len(credentials) == 0
		}
		// Once more, as the shell of a runner does with a value that holds a reference.
		if again := env.Interpolate(plain); again != plain {
			s.addVar(name, again)
		}
	}
	if !config.VisitDeclarations(part, env.InterpolateMarked, visit) {
		s.problem = problemArguments
	}
	s.resolved[key] = s.resolved[key] || resolved
}
