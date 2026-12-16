package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/ScriptonBasestar/dva/internal/config"
)

const (
	configFreshnessSchema    = "dva-config-freshness/1"
	configFreshnessAlgorithm = "sha256-path-nul-sha256-lf-v1"
)

var errConfigFreshnessInputChanged = errors.New("loaded configuration input changed after load")

type configFreshness struct {
	Schema     string                 `json:"schema" yaml:"schema"`
	ConfigFile string                 `json:"config_file" yaml:"config_file"`
	Status     string                 `json:"status" yaml:"status"`
	Algorithm  string                 `json:"algorithm,omitempty" yaml:"algorithm,omitempty"`
	Digest     string                 `json:"digest,omitempty" yaml:"digest,omitempty"`
	Files      []configFreshnessFile  `json:"files,omitempty" yaml:"files,omitempty"`
	Probes     []configFreshnessProbe `json:"probes,omitempty" yaml:"probes,omitempty"`
	Reason     string                 `json:"reason,omitempty" yaml:"reason,omitempty"`
}

type configFreshnessFile struct {
	Path   string `json:"path" yaml:"path"`
	SHA256 string `json:"sha256" yaml:"sha256"`
}

type configFreshnessProbe struct {
	Path    string `json:"path" yaml:"path"`
	Kind    string `json:"kind" yaml:"kind"`
	Present bool   `json:"present" yaml:"present"`
}

// buildConfigFreshness records only paths and raw-file digests. It never copies
// YAML values, command text, environment data, or secrets into the manifest.
func buildConfigFreshness(c *config.Config) configFreshness {
	fresh := configFreshness{Schema: configFreshnessSchema, Status: "partial"}
	if c == nil || c.FilePath() == "" {
		fresh.Reason = "root_config_path_unavailable"
		return fresh
	}

	projectDir, err := filepath.Abs(c.FileDir())
	if err != nil {
		fresh.Reason = "project_path_unavailable"
		return fresh
	}
	configPath, err := configFreshnessRepoPath(projectDir, c.FilePath())
	if err != nil {
		fresh.Reason = "root_config_path_unavailable"
		return fresh
	}
	fresh.ConfigFile = configPath

	files := make([]configFreshnessFile, 0)
	loadedInputs := make(map[string]config.ConfigInputSnapshot)
	for _, snapshot := range c.ConfigInputSnapshots() {
		loadedInputs[filepath.Clean(snapshot.Path)] = snapshot
	}
	includedInputs := make(map[string]bool, len(loadedInputs))
	accountedInputs := make(map[string]bool, len(loadedInputs))
	addFile := func(path string) error {
		rel, err := configFreshnessRepoPath(projectDir, path)
		if err != nil {
			return err
		}
		digest, err := hashConfigFreshnessFile(projectDir, path)
		if err != nil {
			return err
		}
		if snapshot, ok := loadedInputs[filepath.Clean(path)]; ok && (!snapshot.Present || snapshot.SHA256 != digest) {
			return errConfigFreshnessInputChanged
		}
		includedInputs[filepath.Clean(path)] = true
		files = append(files, configFreshnessFile{Path: rel, SHA256: digest})
		return nil
	}

	if err := addFile(c.FilePath()); err != nil {
		fresh.Reason = "root_config_unavailable_or_unsafe"
		if errors.Is(err, errConfigFreshnessInputChanged) {
			fresh.Reason = "loaded_input_changed_since_load"
		}
		return fresh
	}
	accountedInputs[filepath.Clean(c.FilePath())] = true

	modulesDir := filepath.Join(projectDir, config.DotDirName)
	modulesProbe := configFreshnessProbe{Path: configFreshnessPath(projectDir, modulesDir), Kind: "directory"}
	info, statErr := os.Lstat(modulesDir)
	switch {
	case errors.Is(statErr, fs.ErrNotExist):
		fresh.Probes = append(fresh.Probes, modulesProbe)
	case statErr != nil:
		fresh.Reason = "module_inventory_unavailable"
		return fresh
	default:
		modulesProbe.Present = true
		fresh.Probes = append(fresh.Probes, modulesProbe)
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !configFreshnessPathContained(projectDir, modulesDir) {
			fresh.Reason = "module_directory_unsafe"
			return fresh
		}
		entries, err := os.ReadDir(modulesDir)
		if err != nil {
			fresh.Reason = "module_inventory_unavailable"
			return fresh
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".yml") {
				continue
			}
			path := filepath.Join(modulesDir, entry.Name())
			entryInfo, err := os.Lstat(path)
			if err != nil || !entryInfo.Mode().IsRegular() || entryInfo.Mode()&os.ModeSymlink != 0 {
				fresh.Reason = "module_candidate_unsafe"
				return fresh
			}
			if err := addFile(path); err != nil {
				fresh.Reason = "module_candidate_unreadable"
				if errors.Is(err, errConfigFreshnessInputChanged) {
					fresh.Reason = "loaded_input_changed_since_load"
				}
				return fresh
			}
		}
	}
	for path, snapshot := range loadedInputs {
		if snapshot.Present && filepath.Dir(path) == filepath.Clean(modulesDir) && strings.HasSuffix(path, ".yml") {
			if !includedInputs[path] {
				fresh.Reason = "loaded_input_changed_since_load"
				return fresh
			}
			accountedInputs[path] = true
		}
	}

	overridePath := strings.TrimSuffix(c.FilePath(), ".yml") + config.OverrideExt
	overrideProbe := configFreshnessProbe{Path: configFreshnessPath(projectDir, overridePath), Kind: "file"}
	overrideInfo, overrideErr := os.Lstat(overridePath)
	switch {
	case errors.Is(overrideErr, fs.ErrNotExist):
		if snapshot, ok := loadedInputs[filepath.Clean(overridePath)]; ok && snapshot.Present {
			fresh.Reason = "loaded_input_changed_since_load"
			return fresh
		}
		fresh.Probes = append(fresh.Probes, overrideProbe)
		accountedInputs[filepath.Clean(overridePath)] = true
	case overrideErr != nil:
		fresh.Reason = "override_probe_unavailable"
		return fresh
	default:
		overrideProbe.Present = true
		fresh.Probes = append(fresh.Probes, overrideProbe)
		if !overrideInfo.Mode().IsRegular() && overrideInfo.Mode()&os.ModeSymlink == 0 {
			fresh.Reason = "override_unsafe"
			return fresh
		}
		if err := addFile(overridePath); err != nil {
			fresh.Reason = "loaded_input_changed_or_override_unsafe"
			if errors.Is(err, errConfigFreshnessInputChanged) {
				fresh.Reason = "loaded_input_changed_since_load"
			}
			return fresh
		}
		accountedInputs[filepath.Clean(overridePath)] = true
	}
	for path, snapshot := range loadedInputs {
		if snapshot.Present && !accountedInputs[path] {
			fresh.Reason = "loaded_input_outside_inventory"
			return fresh
		}
	}

	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	var records bytes.Buffer
	for _, file := range files {
		records.WriteString(file.Path)
		records.WriteByte(0)
		records.WriteString(file.SHA256)
		records.WriteByte('\n')
	}
	aggregate := sha256.Sum256(records.Bytes())
	fresh.Status = "complete"
	fresh.Algorithm = configFreshnessAlgorithm
	fresh.Digest = hex.EncodeToString(aggregate[:])
	fresh.Files = files
	return fresh
}

func configFreshnessRepoPath(projectDir, path string) (string, error) {
	projectDir, err := filepath.Abs(projectDir)
	if err != nil {
		return "", err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(projectDir, path)
	if err != nil || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", errors.New("path is outside repository")
	}
	rel = filepath.ToSlash(rel)
	if !utf8.ValidString(rel) || strings.Contains(rel, "\\") {
		return "", errors.New("path is not a portable UTF-8 POSIX path")
	}
	return rel, nil
}

func configFreshnessPath(projectDir, path string) string {
	rel, err := configFreshnessRepoPath(projectDir, path)
	if err != nil {
		return ""
	}
	return rel
}

func configFreshnessPathContained(projectDir, path string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	root, err := filepath.EvalSymlinks(projectDir)
	if err != nil {
		return false
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return false
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, resolved)
	return err == nil && !filepath.IsAbs(rel) && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func hashConfigFreshnessFile(projectDir, path string) (string, error) {
	if _, err := configFreshnessRepoPath(projectDir, path); err != nil {
		return "", err
	}
	if !configFreshnessPathContained(projectDir, path) {
		return "", errors.New("path escapes repository")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("path is not a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}
