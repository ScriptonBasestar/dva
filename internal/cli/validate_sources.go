package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/runner"
)

func printConfigSuggestionWarnings(w io.Writer, warnings []string) {
	for _, warning := range warnings {
		_, _ = fmt.Fprintf(w, "[warn] config suggestion: %s\n", warning)
	}
}

func detectConfigSuggestionWarnings(c *config.Config) []string {
	warnings, _ := detectConfigSuggestionWarningsWithSuppressions(c)
	return warnings
}

// detectConfigSuggestionWarningsWithSuppressions is detectConfigSuggestionWarnings plus
// what `suggestion_ignore` and `suggestions:` hid, and which ignore patterns hid nothing.
// See detectConfigDriftWarningsWithSuppressions for why the plain wrapper stays.
func detectConfigSuggestionWarningsWithSuppressions(c *config.Config) ([]string, *suppressionSummary) {
	suppressed := &suppressionSummary{}
	tree := runner.NewInteractionTree(c.Interaction)
	allCommands := tree.List()
	aliasedMakefileTargets, aliasWarnings := suggestionAliasCoverage(c, tree)

	// Build subcommand coverage set: for "app:build ce" → also match "build-ce"
	// This detects when a Makefile target like "build-ce" is already covered by a
	// DVA interaction subcommand under a different parent name.
	commandSet := map[string]bool{}
	subcommandCoverage := map[string]bool{}
	importedLeafSources := map[string]map[string]bool{}
	for name, cmd := range allCommands {
		commandSet[name] = true

		// Walk the segments the tree recorded instead of re-splitting name on spaces:
		// the join is one-way once a segment contains a space, and a consumer that
		// re-splits gets the boundary wrong (TASK-097, expandInto's own comment).
		path := cmd.Path
		if len(path) == 0 {
			path = []string{name}
		}

		// Imported interactions are reachable through their canonical
		// "subproject/name" address (or an explicit as: alias), never through their
		// leaf name alone. Keep the leaf source so an otherwise-valid suggestion can
		// point to the alias that creates a real root route (TASK-352).
		coverageHead := path[0]
		head := coverageHead
		if idx := strings.LastIndex(head, "/"); idx >= 0 {
			leaf := head[idx+1:]
			if len(path) == 1 && cmd.SubprojectName != "" && name == cmd.CanonicalAddress {
				if importedLeafSources[leaf] == nil {
					importedLeafSources[leaf] = map[string]bool{}
				}
				importedLeafSources[leaf][cmd.SubprojectName] = true
			}
			head = leaf
		}

		if len(path) < 2 {
			continue
		}
		// Preserve the canonical imported spelling as well as the leaf spelling.
		// `dva frontend/test e2e` is a real route for `frontend/test-e2e`, while the
		// leaf form keeps TASK-320's coverage for established root Makefile targets.
		if idx := strings.LastIndex(coverageHead, ":"); idx >= 0 {
			coverageHead = coverageHead[idx+1:]
		}
		subcommandCoverage[strings.Join(append([]string{coverageHead}, path[1:]...), "-")] = true
		// "app:build ce" → "build-ce", "test all" → "test-all"
		subParts := append([]string{head}, path[1:]...)
		subcommandCoverage[strings.Join(subParts, "-")] = true
	}

	candidates := map[string]string{}
	for _, target := range extractDocumentedMakefileTargetNamesInDir(c.FileDir()) {
		candidates[target] = "Makefile"
	}
	for _, script := range extractPackageScriptNamesInDir(c.FileDir()) {
		if _, exists := candidates[script]; !exists {
			candidates[script] = "package.json"
		}
	}

	var names []string
	for name := range candidates {
		names = append(names, name)
	}
	sort.Strings(names)

	wrapped := wrappedWorkflowTargets(c)

	// ISSUE-505: what each ignore pattern matched during this pass, and how many of
	// those matches no interaction covers. The coverage skips below run before the
	// ignore match, so a covered name records no suppression of its own — the redundant
	// check needs the record anyway, because a pattern whose every match is covered
	// hides nothing while still naming real targets.
	matchedNames := make([][]string, len(c.SuggestionIgnore))
	uncoveredMatches := make([]int, len(c.SuggestionIgnore))
	hiddenMatches := make([]int, len(c.SuggestionIgnore))

	warnings := append([]string(nil), aliasWarnings...)
	for _, name := range names {
		for i, rule := range c.SuggestionIgnore {
			if rule.Matches(name) {
				matchedNames[i] = append(matchedNames[i], name)
				if !commandSet[name] && !subcommandCoverage[name] && !wrapped[name] &&
					!aliasedMakefileTargets[name] && c.Suggestions.Enabled(suggestionSourceKind(candidates[name])) {
					uncoveredMatches[i]++
				}
			}
		}
		if commandSet[name] {
			continue
		}
		if subcommandCoverage[name] {
			continue
		}
		// docs/56 §3 C-1. Not a suppression: the target is already wrapped, so there is
		// nothing to suggest and nothing for the operator to review.
		if wrapped[name] {
			continue
		}
		if aliasedMakefileTargets[name] {
			continue
		}
		if kind := suggestionSourceKind(candidates[name]); !c.Suggestions.Enabled(kind) {
			suppressed.add(suppressedSuggestion, name, fmt.Sprintf("suggestions.%s: false", kind))
			continue
		}
		if index, rule, ok := matchSuggestionIgnoreRule(name, c.SuggestionIgnore); ok {
			hiddenMatches[index]++
			reason := fmt.Sprintf("suggestion_ignore: %s", rule.Pattern)
			if rule.Reason != "" {
				reason += fmt.Sprintf(" — %s", rule.Reason)
			}
			suppressed.add(suppressedSuggestion, name, reason)
			continue
		}
		// Keep ignore accounting intact even when the matching command belongs
		// in a CI profile instead of a new interaction.
		if isCIEntrypointName(name) {
			continue
		}
		suppressed.suggested = append(suppressed.suggested, name)
		if sources := importedLeafSources[name]; len(sources) > 0 {
			warnings = append(warnings,
				fmt.Sprintf("%s defines %q but it is only imported from %s; add `as: %s` to that interaction import to create a runnable root route",
					candidates[name], name, formatList(sortedSuggestionSources(sources)), name))
			continue
		}
		warnings = append(warnings,
			fmt.Sprintf("%s defines %q but no DVA interaction with the same name exists; consider adding a direct mapping if it is part of the developer workflow",
				candidates[name], name))
	}

	// The universe is every documented target and script before the built-in exclusions,
	// not the candidate list above: see allDocumentedMakefileTargetNamesInDir.
	//
	// An empty universe means nothing was examined — no Makefile and no package.json, or
	// ones that declare no documented target and no script — not that every pattern went
	// unused. Condemning the whole list there would be a verdict drawn from an empty
	// sample, the same reason the drift side skips its stale check when the
	// unregistered-file scan does not run.
	universe := append(allDocumentedMakefileTargetNamesInDir(c.FileDir()), allPackageScriptNamesInDir(c.FileDir())...)
	if len(universe) > 0 {
		suppressed.stale = append(suppressed.stale,
			staleSuggestionIgnoreWarnings(c.SuggestionIgnore, universe, "Makefile target or package.json script")...)
	}
	// A pattern that matched at least one documented name is never stale, so the check
	// above reports an entry whose every match an interaction covers nowhere at all
	// (ISSUE-505). The redundant check needs no empty-sample guard of its own: a warning
	// requires a recorded match, and an empty sample records none.
	suppressed.redundant = append(suppressed.redundant,
		redundantSuggestionIgnoreWarnings(c.SuggestionIgnore, matchedNames, uncoveredMatches)...)
	suppressed.overbroad = append(suppressed.overbroad,
		overbroadSuggestionIgnoreWarnings(c.SuggestionIgnore, hiddenMatches)...)

	return warnings, suppressed
}

// suggestionAliasCoverage returns only aliases whose owning interaction has a
// real root route in the interaction tree. Aliases are validation metadata, not
// executable routes: they merely say that an existing DVA interaction covers a
// named root Makefile target.
func suggestionAliasCoverage(c *config.Config, tree *runner.InteractionTree) (map[string]bool, []string) {
	covered := make(map[string]bool)
	documented := make(map[string]bool)
	for _, target := range allDocumentedMakefileTargetNamesInDir(c.FileDir()) {
		documented[target] = true
	}

	var warnings []string
	var walk func([]string, map[string]*config.InteractionCommand)
	walk = func(parent []string, commands map[string]*config.InteractionCommand) {
		names := make([]string, 0, len(commands))
		for name := range commands {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			cmd := commands[name]
			// Imported metadata belongs to the child owning config. It must not
			// make claims about this root's Makefile, and skipping the root also
			// skips every raw child subcommand whose owner metadata is inherited
			// only when the interaction tree resolves it.
			if cmd == nil || cmd.SubprojectName != "" || cmd.OwnerConfig(c) != c {
				continue
			}
			path := append(append([]string(nil), parent...), name)
			if cmd.SuggestionAliases != nil {
				resolved := tree.Find(path[0], path[1:]...)
				owner := "interaction." + strings.Join(path, ".subcommands.")
				if resolved == nil || !slices.Equal(resolved.Path, path) || !resolved.HasExecutionTarget() {
					warnings = append(warnings, fmt.Sprintf(
						"%s.suggestion_aliases.makefile: interaction has no runnable route; remove the alias or make the interaction runnable", owner))
				} else {
					for _, target := range cmd.SuggestionAliases.Makefile {
						if !documented[target] {
							warnings = append(warnings, fmt.Sprintf(
								"%s.suggestion_aliases.makefile: %q is not a documented root Makefile target; remove or correct the alias", owner, target))
							continue
						}
						covered[target] = true
					}
				}
			}
			walk(path, cmd.Subcommands)
		}
	}
	walk(nil, c.Interaction)
	sort.Strings(warnings)
	return covered, warnings
}

func sortedSuggestionSources(sources map[string]bool) []string {
	names := make([]string, 0, len(sources))
	for name := range sources {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func detectComposeFilesInDir(dir string) []string {
	candidates := []string{
		"docker-compose.yml",
		"docker-compose.yaml",
		"compose.yml",
		"compose.yaml",
	}

	var found []string
	for _, name := range candidates {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			found = append(found, name)
		}
	}

	for _, name := range []string{"docker-compose.override.yml", "docker-compose.override.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			found = append(found, name)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return deduplicateComposeFiles(dir, found)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if hasComposeFileNamePrefix(name) &&
			(strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".yaml")) &&
			!contains(found, name) {
			found = append(found, name)
		}
	}

	if len(found) > 1 {
		primary := []string{}
		rest := []string{}
		for _, file := range found {
			switch filepath.Base(file) {
			case "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml":
				primary = append(primary, file)
			default:
				rest = append(rest, file)
			}
		}
		found = append(primary, rest...)
	}

	return deduplicateComposeFiles(dir, found)
}

// configuredComposeServices returns the services declared in the configured compose files,
// following compose `include:` (composeServiceCollector.collect recurses into it, cycle-safe
// via a visited-path set — see TestDetectConfigDriftWarnings_InteractionServiceFromIncludedComposeMatches).
// TASK-068 originally left `include:` unresolved; TASK-316 Finding 1 found it had since been
// fixed and only this comment still described the old gap.
//
// A file built entirely out of `include:` with no top-level `services:` of its own still
// contributes nothing on its own line, but its included files are visited and do contribute.
// What keeps an incomplete configured corpus from becoming a false positive is the empty-set
// early return in detectConfigDriftWarnings, not anything here: when the configured files
// yield no services at all, this returns an empty map and the interaction-service comparison
// is skipped wholesale. Stated because that is a load-bearing dependency between two functions
// that neither of them declared, and it survives only as long as nobody refactors either half.
func configuredComposeServices(c *config.Config) (map[string]bool, bool) {
	services := map[string]bool{}
	configured, _, complete := configuredComposeFiles(c)
	for _, file := range configured {
		if !composeFileReadable(file.path) {
			complete = false
			continue
		}
		for _, service := range extractComposeServices(file.path) {
			services[service] = true
		}
	}
	return services, complete
}

func composeFileReadable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	return f.Close() == nil
}

func sortedSetKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func formatList(items []string) string {
	if len(items) == 0 {
		return "(none)"
	}
	return strings.Join(items, ", ")
}

func extractDocumentedMakefileTargetNamesInDir(dir string) []string {
	var kept []string
	for _, target := range allDocumentedMakefileTargetNamesInDir(dir) {
		if shouldIgnoreMakefileTarget(target) {
			continue
		}
		kept = append(kept, target)
	}
	return kept
}

// allDocumentedMakefileTargetNamesInDir is the same walk without the built-in exclusions
// shouldIgnoreMakefileTarget applies. It exists for the stale-ignore check: a
// `suggestion_ignore: [docker-*]` entry names targets that do exist, and judging its
// staleness against the already-narrowed list would report it as pointing at nothing the
// moment the built-in rules learned to exclude the same names (docs/56 §6-5).
func allDocumentedMakefileTargetNamesInDir(dir string) []string {
	targets := extractDocumentedTargetNamesFromMakefiles(filepath.Join(dir, "Makefile"))
	sort.Strings(targets)
	return targets
}

// extractDocumentedTargetNamesFromMakefiles follows include directives and
// extracts target names (without descriptions) from documented targets.
func extractDocumentedTargetNamesFromMakefiles(path string) []string {
	seen := map[string]bool{}
	var targets []string
	collectDocumentedTargetNames(path, seen, &targets)
	return targets
}

func collectDocumentedTargetNames(path string, seen map[string]bool, targets *[]string) {
	absPath, _ := filepath.Abs(path)
	if seen[absPath] {
		return
	}
	seen[absPath] = true

	data, err := os.ReadFile(path)
	if err != nil {
		matches, globErr := filepath.Glob(path)
		if globErr != nil || len(matches) == 0 {
			return
		}
		for _, m := range matches {
			collectDocumentedTargetNames(m, seen, targets)
		}
		return
	}

	dir := filepath.Dir(path)
	lines := strings.SplitSeq(string(data), "\n")
	for line := range lines {
		trimmed := strings.TrimSpace(line)

		if includes, ok := makeIncludePaths(trimmed, dir); ok {
			for _, includePath := range includes {
				collectDocumentedTargetNames(includePath, seen, targets)
			}
			continue
		}

		// Extract target: ## description lines
		if strings.Contains(line, "##") && !strings.HasPrefix(line, "#") &&
			!strings.HasPrefix(line, "\t") && !strings.HasPrefix(line, " ") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) != 2 {
				continue
			}
			// `export NAME := value` contains a colon but is a variable assignment,
			// not a target declaration. Do this before splitting its left side into
			// tokens so neither `export` nor NAME becomes a suggestion candidate.
			if strings.HasPrefix(strings.TrimSpace(parts[1]), "=") {
				continue
			}
			// One recipe may serve several targets: `a b: ## desc` declares both, and
			// Make separates them by whitespace. Taking parts[0] whole invented a single
			// target spelled "a b", which no interaction name can ever match, so the
			// suggestion warned about a target that does not exist and stayed silent
			// about the two that do — flow-pipechain's
			// "log-search-bench perf-log-search:" (TASK-320).
			for target := range strings.FieldsSeq(parts[0]) {
				// A `%` pattern rule is kept here even though it can never be suggested:
				// it is a documented target the project really declares, so a
				// `suggestion_ignore: [env-edit-%]` entry naming it hides something and
				// is not stale. shouldIgnoreMakefileTarget drops it from the suggestions.
				if strings.HasPrefix(target, ".") || strings.Contains(target, "$(") {
					continue
				}
				*targets = append(*targets, target)
			}
		}
	}
}

// makeIncludePaths resolves an include/-include directive line to the files it names,
// relative to dir. ok is false when the line is not an include directive.
//
// Make strips a trailing `# comment` and accepts several space-separated files on one
// line. Treating the rest of the line as a single path made
// `include .make/env.mk  # secrets` name a file that does not exist, so every target in
// it vanished — cwrapper's env-* targets were reported as a stale ignore that way.
func makeIncludePaths(trimmed, dir string) ([]string, bool) {
	var rest string
	switch {
	case strings.HasPrefix(trimmed, "-include "):
		rest = strings.TrimPrefix(trimmed, "-include ")
	case strings.HasPrefix(trimmed, "include "):
		rest = strings.TrimPrefix(trimmed, "include ")
	default:
		return nil, false
	}
	if i := strings.Index(rest, "#"); i >= 0 {
		rest = rest[:i]
	}
	var paths []string
	for name := range strings.FieldsSeq(rest) {
		if !filepath.IsAbs(name) {
			name = filepath.Join(dir, name)
		}
		// An unmatched glob or an unexpanded $(VAR) is passed through as-is: the
		// caller's read fails and the include contributes nothing, as before.
		if matches, err := filepath.Glob(name); err == nil && len(matches) > 0 {
			paths = append(paths, matches...)
			continue
		}
		paths = append(paths, name)
	}
	return paths, true
}

// shouldIgnoreMakefileTarget returns true for Makefile targets that are meta/infra
// targets unlikely to be useful as DVA interactions.
func shouldIgnoreMakefileTarget(name string) bool {
	ignoredTargets := map[string]bool{
		// Meta targets
		"help": true, "all": true, "default": true,
		// DVA reserved commands — overlap with built-in DVA commands
		"stop": true, "up": true, "down": true, "restart": true,
		"run": true, config.LogsDirName: true, "build": true,
		// Not DVA commands, kept on their own merit rather than by overlap. `ps` never was
		// one — it is reached as `dva compose ps`. `clean` was, until the command surface
		// was restructured (docs/43); teardown is `dva down <plan> --purge` now, so there
		// is no built-in left for a `make clean` suggestion to collide with. Both stay
		// ignored because this list feeds a suggestion of project commands for
		// `interaction:`, and these two are the build system's own housekeeping.
		"ps": true, "clean": true,
		// Generic infra targets that overlap with DVA modes/stack
		"infra-up": true, "infra-down": true, "infra-start": true, "infra-stop": true,
		// Generic setup/dependency targets handled by provision
		"deps": true, "install": true, "prepare": true, "setup": true,
		"install-hooks": true,
		// Documentation targets
		"docs": true, "docs-build": true, "docs-serve": true,
	}
	if ignoredTargets[name] {
		return true
	}

	// A pattern rule names a family of targets, not one runnable target, so no
	// interaction can be named after it.
	if strings.Contains(name, "%") {
		return true
	}

	// Compose lifecycle suffixes: e.g., dev-full-up, e2e-down, app-logs
	// DVA handles these natively via modes and `dva up/down/logs` commands
	for _, suffix := range []string{"-up", "-down", "-stop", "-restart", "-logs", "-ps", "-build"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}

	// Target families DVA replaces outright (docs/56 §3 C-2). A `docker-shell` or
	// `k8s-apply` target is the orchestration dva.yml took over, not a project command
	// waiting to be wrapped in an interaction — and these prefixes were the bulk of the
	// dogfood suggestion_ignore lists. They are excluded by the rules rather than offered
	// as a `suggestions:` category on purpose (§6-2): a category would make every project
	// re-declare the same judgement, and the two copies drift.
	for _, prefix := range []string{"docker-", "compose-", "k8s-", "helm-"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}

	// A leading underscore is the make convention for an internal helper target — one the
	// author already marked as not part of the developer-facing workflow.
	return strings.HasPrefix(name, "_")
}

func extractPackageScriptNamesInDir(dir string) []string {
	return packageScriptNamesInDir(dir, false)
}

// allPackageScriptNamesInDir is extractPackageScriptNamesInDir without the built-in
// exclusions, for the same reason allDocumentedMakefileTargetNamesInDir exists.
func allPackageScriptNamesInDir(dir string) []string {
	return packageScriptNamesInDir(dir, true)
}

func packageScriptNamesInDir(dir string, all bool) []string {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil
	}

	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return nil
	}

	var scripts []string
	for name := range pkg.Scripts {
		if !all && shouldIgnorePackageScript(name) {
			continue
		}
		scripts = append(scripts, name)
	}
	sort.Strings(scripts)
	return scripts
}

func shouldIgnorePackageScript(name string) bool {
	if name == "" {
		return true
	}
	// Same convention as the Makefile side: `_build` is an internal helper the author
	// already flagged as not developer-facing.
	if strings.HasPrefix(name, "_") {
		return true
	}
	if strings.HasPrefix(name, "pre") && len(name) > 3 {
		return true
	}
	if strings.HasPrefix(name, "post") && len(name) > 4 {
		return true
	}
	switch name {
	case "prepare":
		return true
	default:
		return false
	}
}
