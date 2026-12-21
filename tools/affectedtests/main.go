// Command affectedtests prints Go packages whose tests cover the current change.
//
// It considers the merge-base delta plus staged, unstaged, deleted, renamed, and
// untracked files. Unknown or shared inputs intentionally widen to ./...; the
// selector is edit feedback, never a replacement for commit or full CI.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type packageInfo struct {
	path   string
	dir    string
	deps   []string
	embeds []string
}

type selector struct {
	run    func(args ...string) ([]byte, error)
	reason *string
}

func main() {
	base := flag.String("base", "", "required source ref")
	develop := flag.Bool("develop", false, "select the develop fast gate")
	report := flag.Bool("report-selection", false, "emit selection summary on stderr")
	flag.Parse()
	if *base == "" || flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: affectedtests --base <source-ref>")
		os.Exit(2)
	}
	reason := "unknown_or_shared"
	s := selector{run: gitOrGo, reason: &reason}
	packages, err := s.selectPackagesMode(*base, *develop)
	if err != nil {
		fmt.Fprintf(os.Stderr, "affectedtests: %v\n", err)
		os.Exit(2)
	}
	if *develop {
		if *report {
			kind := "packages"
			if len(packages) == 1 && packages[0] == "DOCS" {
				kind = "docs"
			}
			if len(packages) == 1 && packages[0] == "./..." {
				kind = "full"
			}
			fmt.Fprintln(os.Stderr, selectionSummary(kind, reason, len(packages)))
		}
		fmt.Println(strings.Join(packages, " "))
	} else {
		for _, pkg := range packages {
			fmt.Println(pkg)
		}
	}
}

func selectionSummary(kind, reason string, count int) string {
	if kind != "packages" {
		count = 0
	}
	return fmt.Sprintf("affectedtests_selection_v1 kind=%s reason=%s explicit_package_count=%d", kind, reason, count)
}

func (s selector) setReason(reason string) {
	if s.reason != nil {
		*s.reason = reason
	}
}

func gitOrGo(args ...string) ([]byte, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

func (s selector) selectPackages(base string) ([]string, error) {
	return s.selectPackagesMode(base, false)
}

func (s selector) selectPackagesMode(base string, develop bool) ([]string, error) {
	baseCommit, err := s.run("git", "rev-parse", "--verify", base+"^{commit}")
	if err != nil {
		return nil, fmt.Errorf("cannot resolve base %q: %w", base, err)
	}
	mergeBase, err := s.run("git", "merge-base", strings.TrimSpace(string(baseCommit)), "HEAD")
	if err != nil {
		return nil, fmt.Errorf("cannot determine merge-base with %q: %w", base, err)
	}

	changes := map[string]bool{}
	from := strings.TrimSpace(string(mergeBase))
	for _, args := range [][]string{
		{"git", "diff", "--name-status", "-z", from, "HEAD"},
		// Include paths changed and then restored within a single push. Keep
		// the net diff above for the final tree, including merge resolutions.
		{"git", "log", "--format=", "--no-notes", "--no-show-signature", "--name-status", "-z", "--no-renames", "--diff-merges=first-parent", from + "..HEAD", "--"},
		{"git", "diff", "--name-status", "-z", "--cached"},
		{"git", "diff", "--name-status", "-z"},
		{"git", "ls-files", "-z", "--others", "--exclude-standard"},
	} {
		output, runErr := s.run(args...)
		if runErr != nil {
			return nil, fmt.Errorf("%s: %w", strings.Join(args[:2], " "), runErr)
		}
		paths, deleted, parseErr := changedPaths(args[1] != "ls-files", output)
		if parseErr != nil {
			return nil, parseErr
		}
		if deleted {
			s.setReason("deleted_or_moved")
			return []string{"./..."}, nil
		}
		for _, path := range paths {
			changes[path] = true
		}
	}
	if len(changes) == 0 {
		return nil, errors.New("no tracked or untracked changes; refusing an empty selection")
	}

	var packages []packageInfo
	if develop {
		packages, err = s.packagesDevelop()
	} else {
		packages, err = s.packages()
	}
	if err != nil {
		return nil, err
	}
	var selected []string
	var full bool
	if develop {
		safe := map[string]bool{}
		for path := range changes {
			if monitorName.MatchString(path) {
				safe[path] = s.safeMonitor(path, strings.TrimSpace(string(mergeBase)))
			}
		}
		var reason string
		selected, full, reason = affectedDevelopWithMonitor(packages, mapKeys(changes), safe)
		s.setReason(reason)
	} else {
		selected, full = affected(packages, mapKeys(changes))
	}
	if full {
		return []string{"./..."}, nil
	}
	if len(selected) == 0 {
		return nil, errors.New("no Go package is affected by this change")
	}
	return selected, nil
}

var monitorName = regexp.MustCompile(`^monitors/MON-[0-9]+\.md$`)

// safeMonitor accepts existing regular tracked files only, at all three Git
// snapshots and in the working tree. Any uncertainty retains full selection.
func (s selector) safeMonitor(path, base string) bool {
	for _, part := range []string{"monitors", path} {
		info, err := os.Lstat(part)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if part == "monitors" && !info.IsDir() {
			return false
		}
		if part == path && !info.Mode().IsRegular() {
			return false
		}
	}
	for _, rev := range []string{base, "HEAD"} {
		out, err := s.run("git", "ls-tree", "-z", rev, "--", path)
		if err != nil || !strings.HasPrefix(string(out), "100644 blob ") || !strings.HasSuffix(string(out), "\t"+path+"\x00") {
			return false
		}
	}
	out, err := s.run("git", "ls-files", "--stage", "-z", "--", path)
	return err == nil && strings.HasPrefix(string(out), "100644 ") && strings.Count(string(out), "\x00") == 1 && strings.HasSuffix(string(out), " 0\t"+path+"\x00")
}

// packagesDevelop includes embed inputs, because even a markdown or test-only
// change can affect a package that embeds it.
func (s selector) packagesDevelop() ([]packageInfo, error) {
	output, err := s.run("go", "list", "-json", "./...")
	if err != nil {
		return nil, fmt.Errorf("go list packages and embed inputs: %w", err)
	}
	root, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("read working directory: %w", err)
	}
	var result []packageInfo
	decoder := json.NewDecoder(bytes.NewReader(output))
	for decoder.More() {
		var item struct {
			ImportPath, Dir                             string
			Imports, TestImports, XTestImports          []string
			EmbedFiles, TestEmbedFiles, XTestEmbedFiles []string
		}
		if err := decoder.Decode(&item); err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		if item.ImportPath == "" || item.Dir == "" {
			return nil, errors.New("go list returned an incomplete package")
		}
		rel, relErr := filepath.Rel(root, item.Dir)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return nil, fmt.Errorf("package %s lies outside repository", item.ImportPath)
		}
		pkg := packageInfo{path: item.ImportPath, dir: filepath.ToSlash(rel)}
		pkg.deps = append(pkg.deps, item.Imports...)
		pkg.deps = append(pkg.deps, item.TestImports...)
		pkg.deps = append(pkg.deps, item.XTestImports...)
		embeds := append(item.EmbedFiles, item.TestEmbedFiles...)
		embeds = append(embeds, item.XTestEmbedFiles...)
		for _, embed := range embeds {
			pkg.embeds = append(pkg.embeds, filepath.ToSlash(filepath.Join(rel, embed)))
		}
		result = append(result, pkg)
	}
	if len(result) == 0 {
		return nil, errors.New("go list returned no packages")
	}
	return result, nil
}

func affectedDevelop(packages []packageInfo, paths []string) ([]string, bool) {
	selected, full, _ := affectedDevelopWithMonitor(packages, paths, nil)
	return selected, full
}

func affectedDevelopWithMonitor(packages []packageInfo, paths []string, safe map[string]bool) ([]string, bool, string) {
	byDir := map[string]string{}
	embedded := map[string]bool{}
	for _, pkg := range packages {
		byDir[pkg.dir] = pkg.path
		for _, path := range pkg.embeds {
			embedded[path] = true
		}
	}
	var production []string
	testOnly := map[string]bool{}
	monitor, docs := false, false
	for _, path := range paths {
		path = filepath.ToSlash(path)
		if embedded[path] {
			return nil, true, "embedded"
		}
		if monitorName.MatchString(path) {
			if !safe[path] {
				return nil, true, "unsafe_monitor"
			}
			monitor = true
			continue
		}
		if strings.HasSuffix(path, ".md") && (strings.HasPrefix(path, "docs/") || !strings.Contains(path, "/")) {
			docs = true
			continue
		}
		if !strings.HasSuffix(path, ".go") || strings.HasPrefix(path, "tools/") {
			return nil, true, "unknown_or_shared"
		}
		pkg, ok := byDir[filepath.ToSlash(filepath.Dir(path))]
		if !ok {
			return nil, true, "unknown_or_shared"
		}
		if strings.HasSuffix(path, "_test.go") {
			testOnly[pkg] = true
		} else {
			production = append(production, path)
		}
	}
	if len(production) == 0 && len(testOnly) == 0 {
		if monitor && !docs {
			return []string{"DOCS"}, false, "monitor_only"
		}
		return []string{"DOCS"}, false, "docs_only"
	}
	// The existing selector treats internal/cirun as shared. In develop mode
	// its normal Go files still use the complete reverse dependency graph.
	if len(production) > 0 {
		selected, full := affectedGraph(packages, production)
		if full {
			return nil, true, "unknown_or_shared"
		}
		for _, pkg := range selected {
			testOnly[pkg] = true
		}
	}
	return mapKeys(testOnly), false, "affected_go"
}

func (s selector) packages() ([]packageInfo, error) {
	output, err := s.run("go", "list", "-f", "{{.ImportPath}}\t{{.Dir}}\t{{join .Imports \" \"}} {{join .TestImports \" \"}} {{join .XTestImports \" \"}}", "./...")
	if err != nil {
		return nil, fmt.Errorf("go list packages: %w", err)
	}
	root, err := os.Getwd()
	if err != nil {
		return nil, fmt.Errorf("read working directory: %w", err)
	}
	var result []packageInfo
	for line := range strings.SplitSeq(strings.TrimSuffix(string(output), "\n"), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" {
			return nil, fmt.Errorf("unexpected go list output %q", line)
		}
		rel, relErr := filepath.Rel(root, parts[1])
		if relErr != nil || strings.HasPrefix(rel, "..") {
			return nil, fmt.Errorf("package %s lies outside repository", parts[0])
		}
		result = append(result, packageInfo{path: parts[0], dir: filepath.ToSlash(rel), deps: strings.Fields(parts[2])})
	}
	return result, nil
}

func changedPaths(status bool, output []byte) ([]string, bool, error) {
	if len(output) == 0 {
		return nil, false, nil
	}
	if output[len(output)-1] != 0 {
		return nil, false, errors.New("git name-status output is not NUL terminated")
	}
	fields := bytes.Split(output[:len(output)-1], []byte{0})
	var paths []string
	widen := false
	for len(fields) > 0 {
		if !status {
			if len(fields[0]) == 0 {
				return nil, false, errors.New("git path output contains an empty path")
			}
			paths, fields = append(paths, string(fields[0])), fields[1:]
			continue
		}
		statusField := string(fields[0])
		fields = fields[1:]
		if len(fields) == 0 || !validStatus(statusField) {
			return nil, false, errors.New("malformed git name-status output")
		}
		pathsNeeded := 1
		if statusField[0] == 'R' || statusField[0] == 'C' {
			pathsNeeded = 2
		}
		if len(fields) < pathsNeeded {
			return nil, false, errors.New("malformed git name-status output")
		}
		for _, path := range fields[:pathsNeeded] {
			if len(path) == 0 {
				return nil, false, errors.New("git name-status output contains an empty path")
			}
		}
		if statusField[0] == 'D' || statusField[0] == 'R' || statusField[0] == 'C' || statusField[0] == 'T' {
			widen = true
		}
		for _, path := range fields[:pathsNeeded] {
			paths = append(paths, string(path))
		}
		fields = fields[pathsNeeded:]
	}
	return paths, widen, nil
}

func validStatus(status string) bool {
	if status == "" {
		return false
	}
	if len(status) == 1 {
		return strings.ContainsRune("ADMTUXB", rune(status[0]))
	}
	if (status[0] != 'R' && status[0] != 'C') || len(status) == 1 {
		return false
	}
	for _, r := range status[1:] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func affected(packages []packageInfo, paths []string) ([]string, bool) {
	for _, path := range paths {
		if sharedInput(filepath.ToSlash(path)) {
			return nil, true
		}
	}
	return affectedGraph(packages, paths)
}

func affectedGraph(packages []packageInfo, paths []string) ([]string, bool) {
	byPath := map[string]packageInfo{}
	byDir := map[string]string{}
	for _, pkg := range packages {
		byPath[pkg.path] = pkg
		byDir[pkg.dir] = pkg.path
	}
	seeds := map[string]bool{}
	for _, path := range paths {
		path = filepath.ToSlash(path)
		if !strings.HasSuffix(path, ".go") {
			return nil, true
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		pkg, ok := byDir[dir]
		if !ok {
			return nil, true
		}
		seeds[pkg] = true
	}
	if len(seeds) == 0 {
		return nil, false
	}
	reverse := map[string][]string{}
	for _, pkg := range packages {
		for _, dep := range pkg.deps {
			if _, exists := byPath[dep]; exists {
				reverse[dep] = append(reverse[dep], pkg.path)
			}
		}
	}
	queue := mapKeys(seeds)
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, dependent := range reverse[current] {
			if !seeds[dependent] {
				seeds[dependent] = true
				queue = append(queue, dependent)
			}
		}
	}
	return mapKeys(seeds), false
}

func sharedInput(path string) bool {
	return path == "go.mod" || path == "go.sum" || path == "dva.yml" || path == "Makefile" ||
		strings.HasPrefix(path, ".github/") || strings.HasPrefix(path, "scripts/") ||
		strings.HasPrefix(path, "tools/") || strings.HasPrefix(path, "internal/cirun/")
}

func mapKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for value := range values {
		keys = append(keys, value)
	}
	slices.Sort(keys)
	return keys
}
