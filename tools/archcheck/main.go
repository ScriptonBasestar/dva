// Command archcheck: hold internal package imports to the declared dependency direction.
//
// TASK-539: ARCHITECTURE.md described the boundaries, but nothing failed when code crossed
// one. The table below is the machine-checked owner of that direction. A package missing
// from it fails too, so a new package has to state its dependencies.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strings"
)

const modulePath = "github.com/ScriptonBasestar/dva/"

// allowedImports maps each package to the module packages it may import.
var allowedImports = map[string][]string{
	"internal/federation":     {},
	"cmd/dva-ci-executor":     {"internal/cirun"},
	"cmd/dva":                 {"internal/cli"},
	"internal/agentdeny":      {"internal/config", "internal/runner", "internal/skillinstall", "internal/statedir"},
	"internal/cirun":          {"internal/cirun/ociexec", "internal/federation", "internal/config", "internal/deadline", "internal/dockerprobe", "internal/procgroup", "internal/resourceadmission", "internal/statedir"},
	"internal/cientrymonitor": {},
	"internal/ciretry":        {"internal/procgroup", "internal/statedir"},
	"internal/cirun/ociexec":  {"internal/config"},
	"internal/cli": {
		"internal/agentdeny", "internal/cientrymonitor", "internal/ciretry", "internal/cirun", "internal/compare", "internal/config", "internal/deadline", "internal/exec",
		"internal/jobrun", "internal/lifecycle", "internal/logger", "internal/output", "internal/outrelay",
		"internal/remotetarget", "internal/resourceadmission", "internal/runner", "internal/secretpush", "internal/skillinstall", "internal/statedir", "internal/tracker",
		"internal/tracker/github", "internal/tracker/gitlab", "internal/tracker/jira",
	},
	"internal/compare":           {"internal/config", "internal/lifecycle", "internal/worktarget"},
	"internal/config":            {},
	"internal/deadline":          {},
	"internal/dockerprobe":       {},
	"internal/exec":              {"internal/config", "internal/deadline", "internal/procgroup"},
	"internal/jobrun":            {"internal/ociverify", "internal/remotetarget", "internal/statedir"},
	"internal/lifecycle":         {"internal/config", "internal/deadline", "internal/dockerprobe", "internal/exec"},
	"internal/logger":            {},
	"internal/ociverify":         {},
	"internal/output":            {},
	"internal/outrelay":          {},
	"internal/procgroup":         {},
	"internal/remotetarget":      {},
	"internal/resourceadmission": {"internal/statedir"},
	"internal/runner":            {"internal/config", "internal/exec", "internal/output"},
	"internal/secretpush":        {"internal/remotetarget", "internal/statedir"},
	"internal/skillclaim":        {},
	"internal/statedir":          {},
	"internal/tracker":           {},
	"internal/tracker/github":    {"internal/tracker", "internal/tracker/rest"},
	"internal/tracker/gitlab":    {"internal/tracker", "internal/tracker/rest"},
	"internal/tracker/jira":      {"internal/tracker", "internal/tracker/rest"},
	"internal/tracker/rest":      {"internal/tracker"},
	"internal/worktarget":        {},
	"internal/skillinstall":      {"internal/skillclaim", "internal/statedir", "skills"},
}

// targetOSes covers every OS with build-tagged files; a host-only listing misses the rest.
var targetOSes = []string{"darwin", "linux", "windows"}

func main() {
	graph := map[string][]string{}
	for _, goos := range targetOSes {
		// Field selection skips build staleness and transitive dependency
		// reporting. Keep embed resolution so invalid patterns still fail.
		cmd := exec.Command("go", "list", "-json=ImportPath,Imports,EmbedFiles,TestEmbedFiles,XTestEmbedFiles", "./cmd/...", "./internal/...")
		cmd.Env = append(os.Environ(), "GOOS="+goos)
		out, err := cmd.Output()
		if err != nil {
			if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
				fmt.Fprintf(os.Stderr, "%s", exitErr.Stderr)
			}
			fmt.Fprintf(os.Stderr, "archcheck: go list (GOOS=%s): %v\n", goos, err)
			os.Exit(2)
		}
		packages, err := parseGraph(out)
		if err != nil {
			fmt.Fprintf(os.Stderr, "archcheck: go list (GOOS=%s): %v\n", goos, err)
			os.Exit(2)
		}
		for pkg, imports := range packages {
			graph[pkg] = append(graph[pkg], imports...)
		}
	}
	violations := check(graph, allowedImports)
	report(os.Stdout, violations)
	if len(violations) > 0 {
		os.Exit(1)
	}
}

// go list emits a stream of package objects, including packages without imports.
func parseGraph(listing []byte) (map[string][]string, error) {
	graph := map[string][]string{}
	dec := json.NewDecoder(bytes.NewReader(listing))
	for {
		var pkg struct {
			ImportPath string
			Imports    []string
		}
		err := dec.Decode(&pkg)
		if err == io.EOF {
			if len(graph) == 0 {
				return nil, errors.New("empty package listing")
			}
			return graph, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode package listing: %w", err)
		}
		if pkg.ImportPath == "" {
			return nil, errors.New("missing package import path")
		}
		name := strings.TrimPrefix(pkg.ImportPath, modulePath)
		var imports []string
		for _, imported := range pkg.Imports {
			if rel, ok := strings.CutPrefix(imported, modulePath); ok {
				imports = append(imports, rel)
			}
		}
		graph[name] = imports
	}
}

func check(graph, allowed map[string][]string) []string {
	var violations []string
	for pkg, imports := range graph {
		permitted, known := allowed[pkg]
		if !known {
			violations = append(violations, fmt.Sprintf("%s: not declared in allowedImports", pkg))
			continue
		}
		set := map[string]bool{}
		for _, p := range permitted {
			set[p] = true
		}
		for _, imported := range imports {
			if !set[imported] {
				violations = append(violations, fmt.Sprintf("%s: must not import %s", pkg, imported))
			}
		}
	}
	for pkg := range allowed {
		if _, exists := graph[pkg]; !exists {
			violations = append(violations, fmt.Sprintf("%s: declared in allowedImports but no such package", pkg))
		}
	}
	sort.Strings(violations)
	return slices.Compact(violations)
}

func report(w io.Writer, violations []string) {
	for _, v := range violations {
		_, _ = fmt.Fprintf(w, "ARCH  %s\n", v)
	}
	_, _ = fmt.Fprintf(w, "archcheck: %d violation(s)\n", len(violations))
}
