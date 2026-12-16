package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
	"gopkg.in/yaml.v3"
)

func TestConfigFreshnessUsesDeterministicInputInventory(t *testing.T) {
	dir := t.TempDir()
	moduleDir := filepath.Join(dir, config.DotDirName)
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfigFreshnessFile(t, filepath.Join(dir, config.FileName), "version: \"0.3.0\"\nmodules: [base]\nvars: {api_secret: do-not-print-this}\n")
	writeConfigFreshnessFile(t, filepath.Join(moduleDir, "base.yml"), "vars: {module: base}\n")
	writeConfigFreshnessFile(t, filepath.Join(moduleDir, "unreferenced.yml"), "vars: {candidate: one}\n")
	cfg := loadConfigFreshnessFixture(t, dir)

	first := buildConfigFreshness(cfg)
	if first.Status != "complete" || first.Schema != "dva-config-freshness/1" || first.ConfigFile != "dva.yml" || first.Algorithm != "sha256-path-nul-sha256-lf-v1" {
		t.Fatalf("initial freshness = %#v", first)
	}
	wantPaths := []string{".sb/dva/base.yml", ".sb/dva/unreferenced.yml", "dva.yml"}
	if len(first.Files) != len(wantPaths) {
		t.Fatalf("files = %#v, want paths %v", first.Files, wantPaths)
	}
	for i, want := range wantPaths {
		if first.Files[i].Path != want {
			t.Fatalf("files[%d].path = %q, want %q", i, first.Files[i].Path, want)
		}
	}
	if len(first.Probes) != 2 || first.Probes[0] != (configFreshnessProbe{Path: ".sb/dva", Kind: "directory", Present: true}) || first.Probes[1] != (configFreshnessProbe{Path: "dva.override.yml", Kind: "file", Present: false}) {
		t.Fatalf("probes = %#v", first.Probes)
	}
	if got, want := first.Digest, configFreshnessDigest(first.Files); got != want {
		t.Fatalf("aggregate digest = %q, want %q", got, want)
	}

	newModule := filepath.Join(moduleDir, "new.yml")
	writeConfigFreshnessFile(t, newModule, "vars: {candidate: added}\n")
	added := buildConfigFreshness(cfg)
	if added.Status != "complete" || added.Digest == first.Digest || len(added.Files) != len(first.Files)+1 {
		t.Fatalf("adding an unreferenced module candidate was not detected: first=%#v added=%#v", first, added)
	}
	if err := os.Remove(newModule); err != nil {
		t.Fatal(err)
	}
	removed := buildConfigFreshness(cfg)
	if removed.Status != "complete" || removed.Digest != first.Digest {
		t.Fatalf("removing the candidate did not restore the inventory: %#v", removed)
	}

	manifestJSON, err := json.Marshal(buildManifest(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(manifestJSON), "do-not-print-this") {
		t.Fatalf("manifest freshness leaked a config value: %s", manifestJSON)
	}
}

func TestConfigFreshnessMatchesDocumentedSample(t *testing.T) {
	dir := t.TempDir()
	moduleDir := filepath.Join(dir, config.DotDirName)
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfigFreshnessFile(t, filepath.Join(dir, "dva.yml"), "version: \"0.3.0\"\n")
	writeConfigFreshnessFile(t, filepath.Join(moduleDir, "ci.yml"), "ci: {}\n")
	fresh := buildConfigFreshness(loadConfigFreshnessFixture(t, dir))
	if fresh.Status != "complete" || fresh.ConfigFile != "dva.yml" || fresh.Digest != "a42b489f1893eda4b3385936f35c563dbeb2689d5b039deed71e3465dc114e5a" {
		t.Fatalf("freshness sample drifted from docs: %#v", fresh)
	}
}

func TestConfigFreshnessTracksModuleDirectoryAppearanceAndRemoval(t *testing.T) {
	dir := t.TempDir()
	rootPath := filepath.Join(dir, config.FileName)
	writeConfigFreshnessFile(t, rootPath, "version: \"0.3.0\"\n")
	cfg := loadConfigFreshnessFixture(t, dir)
	withoutModules := buildConfigFreshness(cfg)
	if withoutModules.Status != "complete" || withoutModules.Probes[0] != (configFreshnessProbe{Path: ".sb/dva", Kind: "directory", Present: false}) {
		t.Fatalf("absent module directory was not probed: %#v", withoutModules)
	}

	moduleDir := filepath.Join(dir, config.DotDirName)
	modulePath := filepath.Join(moduleDir, "new.yml")
	writeConfigFreshnessFile(t, modulePath, "vars: {candidate: new}\n")
	withModules := buildConfigFreshness(cfg)
	if withModules.Status != "complete" || withModules.Probes[0] != (configFreshnessProbe{Path: ".sb/dva", Kind: "directory", Present: true}) || withModules.Digest == withoutModules.Digest || len(withModules.Files) != len(withoutModules.Files)+1 {
		t.Fatalf("module directory appearance was not reflected: without=%#v with=%#v", withoutModules, withModules)
	}

	if err := os.Remove(modulePath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(moduleDir); err != nil {
		t.Fatal(err)
	}
	removedModules := buildConfigFreshness(cfg)
	if removedModules.Status != "complete" || removedModules.Probes[0].Present || removedModules.Digest != withoutModules.Digest {
		t.Fatalf("module directory removal was not reflected: %#v", removedModules)
	}
}

func TestManifestConfigFreshnessJSONAndYAMLParity(t *testing.T) {
	dir := t.TempDir()
	rootPath := filepath.Join(dir, config.FileName)
	writeConfigFreshnessFile(t, rootPath, "version: \"0.3.0\"\n")
	cfg := loadConfigFreshnessFixture(t, dir)
	assertManifestConfigFreshnessParity(t, buildManifest(cfg), true)

	writeConfigFreshnessFile(t, rootPath, "version: \"0.3.0\"\nvars: {changed: true}\n")
	partial := buildManifest(cfg)
	if partial.ConfigFreshness.Status != "partial" {
		t.Fatalf("changed input should produce partial freshness, got %#v", partial.ConfigFreshness)
	}
	assertManifestConfigFreshnessParity(t, partial, false)
}

func assertManifestConfigFreshnessParity(t *testing.T, manifest *Manifest, complete bool) {
	t.Helper()
	jsonData, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	yamlData, err := yaml.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var jsonDocument, yamlDocument map[string]any
	if err := json.Unmarshal(jsonData, &jsonDocument); err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(yamlData, &yamlDocument); err != nil {
		t.Fatal(err)
	}
	jsonFreshness, jsonOK := jsonDocument["config_freshness"]
	yamlFreshness, yamlOK := yamlDocument["config_freshness"]
	if !jsonOK || !yamlOK || !reflect.DeepEqual(jsonFreshness, yamlFreshness) {
		t.Fatalf("config_freshness JSON/YAML diverged:\nJSON: %s\nYAML: %s", jsonData, yamlData)
	}
	freshness := yamlFreshness.(map[string]any)
	if _, wrongKey := freshness["configfile"]; wrongKey {
		t.Fatalf("YAML used configfile instead of config_file: %s", yamlData)
	}
	_, hasDigest := freshness["digest"]
	_, hasFiles := freshness["files"]
	_, hasAlgorithm := freshness["algorithm"]
	if hasDigest != complete || hasFiles != complete || hasAlgorithm != complete {
		t.Fatalf("YAML partial omission mismatch (complete=%t): %s", complete, yamlData)
	}
}

func TestConfigFreshnessTracksOverridePresenceAndLoadedBytes(t *testing.T) {
	dir := t.TempDir()
	moduleDir := filepath.Join(dir, config.DotDirName)
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	rootPath := filepath.Join(dir, config.FileName)
	modulePath := filepath.Join(moduleDir, "base.yml")
	writeConfigFreshnessFile(t, rootPath, "version: \"0.3.0\"\nmodules: [base]\n")
	writeConfigFreshnessFile(t, modulePath, "vars: {module: base}\n")

	cfg := loadConfigFreshnessFixture(t, dir)
	overridePath := filepath.Join(dir, "dva.override.yml")
	writeConfigFreshnessFile(t, overridePath, "vars: {override: true}\n")
	if fresh := buildConfigFreshness(cfg); fresh.Status != "partial" || fresh.Reason != "loaded_input_changed_since_load" || fresh.Digest != "" || len(fresh.Files) != 0 {
		t.Fatalf("new override after load claimed complete freshness: %#v", fresh)
	}

	cfg = loadConfigFreshnessFixture(t, dir)
	freshWithOverride := buildConfigFreshness(cfg)
	if freshWithOverride.Status != "complete" || len(freshWithOverride.Probes) != 2 || !freshWithOverride.Probes[1].Present {
		t.Fatalf("present override missing from freshness: %#v", freshWithOverride)
	}
	if err := os.Remove(overridePath); err != nil {
		t.Fatal(err)
	}
	if fresh := buildConfigFreshness(cfg); fresh.Status != "partial" || fresh.Reason != "loaded_input_changed_since_load" {
		t.Fatalf("removed loaded override claimed complete freshness: %#v", fresh)
	}

	cfg = loadConfigFreshnessFixture(t, dir)
	writeConfigFreshnessFile(t, rootPath, "version: \"0.3.0\"\nmodules: [base]\nvars: {changed: true}\n")
	partial := buildConfigFreshness(cfg)
	if partial.Status != "partial" || partial.Reason != "loaded_input_changed_since_load" {
		t.Fatalf("changed root config claimed complete freshness: %#v", partial)
	}
	partialJSON, err := json.Marshal(partial)
	if err != nil {
		t.Fatal(err)
	}
	var partialObject map[string]json.RawMessage
	if err := json.Unmarshal(partialJSON, &partialObject); err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"algorithm", "digest", "files"} {
		if _, ok := partialObject[absent]; ok {
			t.Errorf("partial freshness serialized %q: %s", absent, partialJSON)
		}
	}

	writeConfigFreshnessFile(t, rootPath, "version: \"0.3.0\"\nmodules: [base]\n")
	cfg = loadConfigFreshnessFixture(t, dir)
	writeConfigFreshnessFile(t, modulePath, "vars: {module: changed}\n")
	if fresh := buildConfigFreshness(cfg); fresh.Status != "partial" || fresh.Reason != "loaded_input_changed_since_load" {
		t.Fatalf("changed loaded module claimed complete freshness: %#v", fresh)
	}
}

func TestConfigFreshnessRejectsSymlinkModuleCandidate(t *testing.T) {
	dir := t.TempDir()
	moduleDir := filepath.Join(dir, config.DotDirName)
	if err := os.MkdirAll(moduleDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfigFreshnessFile(t, filepath.Join(dir, config.FileName), "version: \"0.3.0\"\n")
	outsidePath := filepath.Join(t.TempDir(), "outside.yml")
	writeConfigFreshnessFile(t, outsidePath, "vars: {secret: outside}\n")
	if err := os.Symlink(outsidePath, filepath.Join(moduleDir, "external.yml")); err != nil {
		t.Fatal(err)
	}
	fresh := buildConfigFreshness(loadConfigFreshnessFixture(t, dir))
	if fresh.Status != "partial" || fresh.Digest != "" || len(fresh.Files) != 0 {
		t.Fatalf("symlink candidate claimed complete freshness: %#v", fresh)
	}
}

func loadConfigFreshnessFixture(t *testing.T, dir string) *config.Config {
	t.Helper()
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func writeConfigFreshnessFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func configFreshnessDigest(files []configFreshnessFile) string {
	ordered := append([]configFreshnessFile(nil), files...)
	// The production function has already sorted paths. Recompute only the exact
	// byte framing here so the test pins the public digest contract independently.
	var records strings.Builder
	for _, file := range ordered {
		records.WriteString(file.Path)
		records.WriteByte(0)
		records.WriteString(file.SHA256)
		records.WriteByte('\n')
	}
	digest := sha256.Sum256([]byte(records.String()))
	return hex.EncodeToString(digest[:])
}
