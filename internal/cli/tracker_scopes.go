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
// The list is incomplete when one of these scopes leaves a secret argument unresolved, even if
// another scope resolves it: a run can get the value from its process environment or from --var.
// See also addReferenced.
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
		for _, command := range tree.List() {
			for _, base := range environments[owner] {
				env := base.Clone()
				s.mergeVars(env, command.Environment)
				s.addArguments(env, &config.InteractionCommand{DefaultArgs: command.DefaultArgs})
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
			s.addArguments(env, tool)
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

// addArguments adds the secret arguments of part as env resolves them. An argument that is itself
// a reference, such as $ARGS, can hold any arguments, so each declared value of it is read too.
func (s *trackerSecrets) addArguments(env *config.Environment, part any) {
	for _, text := range s.readArguments(env, part) {
		for word := range strings.FieldsSeq(text) {
			if word = strings.TrimLeft(word, `"'(`); !strings.HasPrefix(word, "$") {
				continue
			}
			for _, name := range config.ReferencedNames(word) {
				for _, value := range s.declared[name] {
					s.readArguments(env, &config.InteractionCommand{DefaultArgs: value})
				}
				s.checkLinks(env, name)
			}
		}
	}
}

// readArguments adds the secret arguments of part and returns their text as declared.
func (s *trackerSecrets) readArguments(env *config.Environment, part any) (texts []string) {
	// As declared first, which shows the references of each secret argument.
	declared := func(text string) string {
		texts = append(texts, text)
		return text
	}
	complete := config.VisitDeclarations(part, declared, func(name, value string) {
		secret := s.addVar(name, value)
		if s.addMarked(name, env.InterpolateMarked(value)) || secret {
			s.addReferenced(env, value)
		}
	})
	// Then expanded, since a value can hold more arguments.
	expanded := config.VisitDeclarations(part, env.InterpolateMarked, func(name, value string) {
		s.addMarked(name, value)
	})
	if !complete || !expanded {
		s.problem = problemArguments
	}
	return texts
}

// addMarked adds a result of InterpolateMarked and reports whether it is secret. A secret with an
// unresolved part makes the list incomplete.
func (s *trackerSecrets) addMarked(name, value string) bool {
	credentials, _ := urlCredentials(value)
	plain := strings.ReplaceAll(value, config.UnresolvedMark, "")
	secret := s.addVar(name, plain) || len(credentials) > 0
	if secret && plain != value {
		s.problem = problemReference
	}
	return secret
}

// addReferenced adds every declared value of the variables in value, which is a secret argument. A
// CI step or an environments.<name> can replace a variable of any scope with its own value.
func (s *trackerSecrets) addReferenced(env *config.Environment, value string) {
	for _, name := range config.ReferencedNames(value) {
		for _, declared := range s.declared[name] {
			s.add(declared, strings.ReplaceAll(env.InterpolateMarked(declared), config.UnresolvedMark, ""))
		}
		s.checkLinks(env, name)
	}
}

// checkLinks makes the list incomplete when a declared value of name holds a further reference,
// unless the whole chain is the same everywhere. Values are not combined across scopes.
func (s *trackerSecrets) checkLinks(env *config.Environment, name string) {
	if slices.ContainsFunc(s.declared[name], config.HasReference) && !s.sameEverywhere(env, name, map[string]bool{}) {
		s.problem = problemReference
	}
}

// sameEverywhere reports whether name and every variable behind it has one declared value at most,
// without a shell expansion or a reference that env does not resolve.
func (s *trackerSecrets) sameEverywhere(env *config.Environment, name string, seen map[string]bool) bool {
	if seen[name] {
		return true
	}
	seen[name] = true
	if len(s.declared[name]) > 1 {
		return false
	}
	for _, value := range s.declared[name] {
		if strings.Contains(env.InterpolateMarked(value), config.UnresolvedMark) {
			return false
		}
		for _, next := range config.ReferencedNames(value) {
			if !s.sameEverywhere(env, next, seen) {
				return false
			}
		}
	}
	return true
}
