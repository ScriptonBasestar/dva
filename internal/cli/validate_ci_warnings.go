package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// CI entrypoints are candidates for review. Names alone are not proof that a
// command runs tests or bypasses a policy, and command bodies are never emitted.
var ciName = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)
var canonicalCI = regexp.MustCompile(`^(?:[A-Za-z0-9_./-]*/)?dva[ \t]+ci[ \t]+[A-Za-z0-9_.-]+(?:[ \t]+[A-Za-z0-9_./:=+-]+)*[ \t]*$`)

func isCIEntrypointName(name string) bool {
	if !ciName.MatchString(name) {
		return false
	}
	switch strings.ToLower(name) {
	case "check", "dev-check", "dev-tools-check":
		return true
	}
	for _, part := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '-' || r == '_' || r == ':' || r == '.'
	}) {
		if part == "ci" || part == "test" || part == "tests" {
			return true
		}
	}
	return false
}

func isCanonicalCICommand(command string) bool {
	return canonicalCI.MatchString(strings.TrimSpace(command))
}

func detectCIEntrypointWarnings(c *config.Config) []string {
	var warnings []string
	add := func(kind, name string) {
		if !ciName.MatchString(name) {
			return
		}
		warnings = append(warnings, fmt.Sprintf("review CI entrypoint\nSource: %s\nName: %s", kind, name))
	}
	makeCIEntrypoints(filepath.Join(c.FileDir(), "Makefile"), map[string]bool{}, add)
	data, err := os.ReadFile(filepath.Join(c.FileDir(), "package.json"))
	if err == nil {
		var pkg struct {
			Scripts map[string]string `json:"scripts"`
		}
		if json.Unmarshal(data, &pkg) == nil {
			for name, command := range pkg.Scripts {
				if isCIEntrypointName(name) && !isCanonicalCICommand(command) {
					add("package.json", name)
				}
			}
		}
	}
	var walk func(string, map[string]*config.InteractionCommand)
	walk = func(prefix string, commands map[string]*config.InteractionCommand) {
		for name, cmd := range commands {
			if cmd == nil || !ciName.MatchString(name) {
				continue
			}
			path := name
			if prefix != "" {
				path = prefix + "." + name
			}
			// A standalone application's test interaction need not be a CI
			// wrapper. Report it when there is a profile to consolidate with.
			explicit := name == "full-ci" || name == "dev-check" || name == "dev-tools-check" || name == "ci"
			if (explicit || (c.CI != nil && (len(c.CI.Profiles) > 0 || c.CI.Contract == config.StandardCIContract) && isCIEntrypointName(name))) && !isCanonicalCICommand(cmd.Command) {
				add("interaction", path)
			}
			walk(path, cmd.Subcommands)
		}
	}
	walk("", c.Interaction)
	sort.Strings(warnings)
	return warnings
}

// Inspect documented literal targets and recipes only. Dynamic Make expansions
// and undocumented helpers remain outside this advisory scan.
func makeCIEntrypoints(path string, seen map[string]bool, add func(string, string)) {
	abs, err := filepath.Abs(path)
	if err != nil || seen[abs] {
		return
	}
	seen[abs] = true
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var names, recipes []string
	hasPrerequisites := false
	flush := func() {
		canonical := !hasPrerequisites && len(recipes) == 1 && isCanonicalCICommand(strings.TrimLeft(recipes[0], "@+- \t"))
		if !canonical {
			for _, name := range names {
				if isCIEntrypointName(name) {
					add("Makefile", name)
				}
			}
		}
		names, recipes = nil, nil
		hasPrerequisites = false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "\t") {
			if len(names) > 0 {
				recipes = append(recipes, line)
			}
			continue
		}
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		flush()
		if includes, ok := makeIncludePaths(strings.TrimSpace(line), filepath.Dir(path)); ok {
			for _, include := range includes {
				makeCIEntrypoints(include, seen, add)
			}
			continue
		}
		if !strings.Contains(line, "##") || strings.HasPrefix(line, " ") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		if len(parts) == 2 && !strings.HasPrefix(strings.TrimSpace(parts[1]), "=") {
			names = strings.Fields(parts[0])
			hasPrerequisites = strings.TrimSpace(strings.SplitN(parts[1], "#", 2)[0]) != ""
		}
	}
	flush()
}
