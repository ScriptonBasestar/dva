package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	bundledSkills "github.com/ScriptonBasestar/dva/skills"
)

func checkTargetSkillLinks(root string, inventory []InventoryEntry) (int, []string, error) {
	files, err := targetSkillFiles(root, inventory)
	if err != nil {
		return 0, nil, err
	}
	checked, broken := checkSkillBundleLinks(files)
	return checked, broken, nil
}

func targetSkillFiles(root string, inventory []InventoryEntry) (map[string]string, error) {
	known := make(map[string]struct{}, len(bundledSkills.Names))
	for _, name := range bundledSkills.Names {
		known[name] = struct{}{}
	}
	files := make(map[string]string)
	for _, entry := range inventory {
		clean := path.Clean(entry.Path)
		if clean != entry.Path || !strings.HasPrefix(clean, "skills/") || isSymlinkMode(entry.Mode) {
			continue
		}
		relative := strings.TrimPrefix(clean, "skills/")
		name, rest, found := strings.Cut(relative, "/")
		if !found || rest == "" {
			continue
		}
		if _, ok := known[name]; !ok {
			continue
		}
		content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(clean)))
		if err != nil {
			return nil, fmt.Errorf("read skill bundle source %s: %w", clean, err)
		}
		files[relative] = string(content)
	}
	return files, nil
}

func checkSkillBundleLinks(files map[string]string) (int, []string) {
	paths := make([]string, 0, len(files))
	pathSet := make(map[string]struct{}, len(files))
	anchors := make(map[string]map[string]struct{}, len(files))
	for filePath, content := range files {
		clean := path.Clean(filePath)
		if clean != filePath || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			return 0, []string{fmt.Sprintf("invalid embedded skill path %q", filePath)}
		}
		paths = append(paths, clean)
		pathSet[clean] = struct{}{}
		if isMarkdownPath(clean) {
			anchors[clean] = collectAnchors(content)
		}
	}
	sort.Strings(paths)
	loadAnchors := func(target string) (map[string]struct{}, bool) {
		found, ok := anchors[target]
		return found, ok
	}

	checked := 0
	var broken []string
	for _, filePath := range paths {
		content := files[filePath]
		if !isMarkdownPath(filePath) {
			continue
		}
		for _, link := range extractLinks(content) {
			if isExternalLink(link.Target) {
				continue
			}
			checked++
			if outcome := checkOneLink(filePath, link, pathSet, loadAnchors); outcome.broken != "" {
				broken = append(broken, outcome.broken)
			}
		}
	}
	return checked, broken
}
