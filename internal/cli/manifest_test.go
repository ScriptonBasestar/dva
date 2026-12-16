package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

func TestManifestIncludesStandardCIEntrypoints(t *testing.T) {
	step := []config.CIStep{{Uses: "lint"}}
	c := &config.Config{CI: &config.CIConfig{
		Contract:  config.StandardCIContract,
		Checks:    map[string]config.CIStep{"lint": {Run: "make lint"}},
		Dev:       &config.CIProfile{Steps: step},
		Commit:    &config.CIProfile{Steps: step},
		Integrate: &config.CIProfile{Steps: step},
		Full:      &config.CIProfile{Steps: step},
		Profiles:  map[string]config.CIProfile{"quick": {Kind: "test", Steps: step}},
	}}
	m := buildManifest(c)
	if m.CIContract != config.StandardCIContract || m.CIContractRevision != config.StandardCIContractRevision {
		t.Fatalf("manifest contract = %q revision %q", m.CIContract, m.CIContractRevision)
	}
	if len(m.CIEntrypoints) != 4 || len(m.CIEntrypointInfo) != 4 || m.CIEntrypointInfo[0].Name != "dev" || m.CIEntrypointInfo[0].Purpose == "" || len(m.CIChecks) != 1 || m.CIChecks[0] != "lint" {
		t.Fatalf("manifest CI metadata = %#v, entrypoint info %#v, checks %#v", m.CIEntrypoints, m.CIEntrypointInfo, m.CIChecks)
	}
	for _, name := range append(config.StandardCIEntrypointNames(), "quick") {
		if _, ok := m.CIProfiles[name]; !ok {
			t.Errorf("manifest omits resolved CI entrypoint/profile %q", name)
		}
	}
}

func TestManifestKeepsLegacyCIContractMetadataOptional(t *testing.T) {
	c := &config.Config{CI: &config.CIConfig{
		Profiles: map[string]config.CIProfile{
			"quick": {Kind: "test", Steps: []config.CIStep{{Name: "smoke", Run: "make smoke"}}},
		},
	}}
	manifest := buildManifest(c)
	if manifest.SchemaVersion != "1.16" {
		t.Fatalf("manifest schema version = %q, want 1.16", manifest.SchemaVersion)
	}
	if manifest.CIContract != "" || manifest.CIContractRevision != "" || len(manifest.CIEntrypoints) != 0 || len(manifest.CIEntrypointInfo) != 0 || len(manifest.CIChecks) != 0 {
		t.Fatalf("legacy manifest unexpectedly includes standard CI metadata: %#v", manifest)
	}
	if len(manifest.CIProfiles) != 1 || manifest.CIProfiles["quick"].Steps[0].Name != "smoke" {
		t.Fatalf("legacy optional profile was not preserved: %#v", manifest.CIProfiles)
	}
}

func TestBuildManifest_MinimalConfig(t *testing.T) {
	c := &config.Config{
		Version: "0.1.22",
		Stack: map[string]*config.LifecycleEntry{
			"compose": {
				Order: 10,
				Compose: &config.ComposePluginConfig{
					Files: []string{"compose.yml"},
				},
			},
		},
	}

	m := buildManifest(c)

	if m.DvaVersion != config.Version {
		t.Errorf("DvaVersion = %q, want %q", m.DvaVersion, config.Version)
	}
	if m.SchemaVersion != "1.16" {
		t.Errorf("SchemaVersion = %q, want %q", m.SchemaVersion, "1.16")
	}
	if len(m.ComposeFiles) != 1 || m.ComposeFiles[0] != "compose.yml" {
		t.Errorf("ComposeFiles = %v, want [compose.yml]", m.ComposeFiles)
	}
	if len(m.StaticCommands) == 0 {
		t.Error("StaticCommands should not be empty")
	}
	if _, ok := m.StaticCommands["up"]; !ok {
		t.Error("StaticCommands should contain 'up'")
	}
	if len(m.Runners) != 3 {
		t.Errorf("Runners = %d, want 3", len(m.Runners))
	}
}

func TestBuildManifest_WithInteraction(t *testing.T) {
	c := &config.Config{
		Interaction: map[string]*config.InteractionCommand{
			"test": {
				Description: "Run tests",
				Command:     "make test",
			},
			"lint": {
				Description: "Run linter",
				Command:     "make lint",
				Service:     "app",
				Compose:     &config.ComposeOptions{Method: "exec"},
			},
		},
	}

	m := buildManifest(c)

	if len(m.DynamicCommands) != 2 {
		t.Fatalf("DynamicCommands = %d, want 2", len(m.DynamicCommands))
	}

	testCmd, ok := m.DynamicCommands["test"]
	if !ok {
		t.Fatal("missing 'test' in DynamicCommands")
	}
	if testCmd.Description != "Run tests" {
		t.Errorf("test.Description = %q", testCmd.Description)
	}
	if testCmd.Runner != "Local" {
		t.Errorf("test.Runner = %q, want 'local'", testCmd.Runner)
	}

	lintCmd := m.DynamicCommands["lint"]
	if lintCmd.Service != "app" {
		t.Errorf("lint.Service = %q, want 'app'", lintCmd.Service)
	}
	if lintCmd.ComposeMethod != "exec" {
		t.Errorf("lint.ComposeMethod = %q, want 'exec'", lintCmd.ComposeMethod)
	}
}

func TestBuildManifest_WithHealthChecks(t *testing.T) {
	c := &config.Config{
		HealthChecks: map[string]config.HealthCheckConfig{
			"db": {
				Type:    "tcp",
				Address: "localhost:5432",
			},
			"api": {
				Type: "http",
				URL:  "http://localhost:8080/health",
			},
		},
	}

	m := buildManifest(c)

	if len(m.HealthChecks) != 2 {
		t.Fatalf("HealthChecks = %d, want 2", len(m.HealthChecks))
	}
	db := m.HealthChecks["db"]
	if db.Type != "tcp" || db.Address != "localhost:5432" {
		t.Errorf("db health check = %+v", db)
	}
}

// TestBuildManifest_MarksUnreachableHealthCheckStart covers TASK-179: top-level
// health_checks.start only runs through modes, so a config with start and no
// modes.*.health_checks reference must carry start_unreachable on the manifest
// entry. Start itself stays published so the mark can be contrasted with the
// declared command — presence of the mark is the signal, not absence of start.
func TestBuildManifest_MarksUnreachableHealthCheckStart(t *testing.T) {
	c := &config.Config{
		HealthChecks: map[string]config.HealthCheckConfig{
			"api": {
				Type:  "http",
				URL:   "http://localhost:8080/health",
				Start: "make run-api",
			},
			"web": {
				Type:      "http",
				URL:       "http://localhost:3000",
				StartHint: "start the web UI",
			},
			// readiness-only: no start/start_hint → no mark (nothing claims to auto-start)
			"probe": {
				Type:    "tcp",
				Address: "localhost:5432",
			},
		},
	}

	m := buildManifest(c)

	api := m.HealthChecks["api"]
	if !api.StartUnreachable {
		t.Errorf("api: start_unreachable = false, want true")
	}
	if api.Start != "make run-api" {
		t.Errorf("api: start = %q, want published so the mark can be contrasted", api.Start)
	}
	if !strings.Contains(api.StartUnreachableReason, "top-level health_checks are not run by plans") {
		t.Errorf("api: start_unreachable_reason = %q, want validate-shaped reason", api.StartUnreachableReason)
	}
	if !strings.Contains(api.StartUnreachableReason, "health_checks.api") {
		t.Errorf("api: reason should name the check: %q", api.StartUnreachableReason)
	}

	web := m.HealthChecks["web"]
	if !web.StartUnreachable {
		t.Errorf("web: start_unreachable = false, want true (start_hint alone is dead too)")
	}
	if web.StartHint != "start the web UI" {
		t.Errorf("web: start_hint should stay published, got %q", web.StartHint)
	}
	if !strings.Contains(web.StartUnreachableReason, "start_hint") {
		t.Errorf("web: reason should name start_hint: %q", web.StartUnreachableReason)
	}

	probe := m.HealthChecks["probe"]
	if probe.StartUnreachable {
		t.Errorf("probe: readiness-only must not be marked, got reason %q", probe.StartUnreachableReason)
	}
	if probe.StartUnreachableReason != "" {
		t.Errorf("probe: start_unreachable_reason = %q, want empty", probe.StartUnreachableReason)
	}
}

func TestBuildManifest_TopLevelHealthCheckStartIsAlwaysUnreachable(t *testing.T) {
	c := &config.Config{
		HealthChecks: map[string]config.HealthCheckConfig{
			"api":    {Type: "http", Start: "make run-api"},
			"worker": {Type: "http", Start: "make run-worker"},
		},
	}

	m := buildManifest(c)

	api := m.HealthChecks["api"]
	if !api.StartUnreachable {
		t.Errorf("api top-level start must be marked unreachable: %+v", api)
	}
	if !strings.Contains(api.StartUnreachableReason, "top-level health_checks are not run by plans") {
		t.Errorf("api reason = %q, want plan-start explanation", api.StartUnreachableReason)
	}
	if api.Start != "make run-api" {
		t.Errorf("api start = %q, want make run-api", api.Start)
	}

	worker := m.HealthChecks["worker"]
	if !worker.StartUnreachable {
		t.Errorf("worker is not referenced — must be marked")
	}
	if !strings.Contains(worker.StartUnreachableReason, "health_checks.worker") {
		t.Errorf("worker reason = %q", worker.StartUnreachableReason)
	}
}

func TestBuildManifest_WithPodCommand(t *testing.T) {
	c := &config.Config{
		Interaction: map[string]*config.InteractionCommand{
			"deploy": {
				Description: "Deploy app",
				Command:     "kubectl apply -f .",
				Pod:         "api-server",
			},
		},
	}

	m := buildManifest(c)

	deploy, ok := m.DynamicCommands["deploy"]
	if !ok {
		t.Fatal("missing 'deploy' in DynamicCommands")
	}
	if deploy.Pod != "api-server" {
		t.Errorf("deploy.Pod = %q, want 'api-server'", deploy.Pod)
	}
	if deploy.Runner != "Kubectl" {
		t.Errorf("deploy.Runner = %q, want 'Kubectl'", deploy.Runner)
	}
}

func TestBuildManifest_WithEnvironment(t *testing.T) {
	c := &config.Config{
		Environment: map[string]string{
			"DB_HOST": "localhost",
			"APP_ENV": "development",
		},
	}

	m := buildManifest(c)

	if len(m.EnvKeys) != 2 {
		t.Fatalf("EnvKeys = %d, want 2", len(m.EnvKeys))
	}
	// Should be sorted
	if m.EnvKeys[0] != "APP_ENV" || m.EnvKeys[1] != "DB_HOST" {
		t.Errorf("EnvKeys = %v, want [APP_ENV, DB_HOST]", m.EnvKeys)
	}
}

func TestBuildManifest_WithMissingPlaceholderSubproject(t *testing.T) {
	tmpDir := t.TempDir()
	subDir := filepath.Join(tmpDir, "ready")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("create subproject dir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(subDir, config.FileName), []byte(`
version: "0.1.0"
interaction:
  shell:
    description: "Open shell"
    command: "bash"
`), 0644); err != nil {
		t.Fatalf("write subproject config: %v", err)
	}

	if err := os.WriteFile(filepath.Join(tmpDir, config.FileName), []byte(`
version: "0.1.0"
subprojects:
  pending:
    path: pending
  ready:
    path: ready
`), 0644); err != nil {
		t.Fatalf("write parent config: %v", err)
	}

	c, err := config.Load(tmpDir)
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}

	m := buildManifest(c)

	if len(m.Subprojects) != 2 {
		t.Fatalf("Subprojects = %d, want 2", len(m.Subprojects))
	}
	if _, ok := m.Subprojects["pending"]; !ok {
		t.Fatal("missing placeholder subproject")
	}
	if len(m.Subprojects["pending"].Commands) != 0 {
		t.Errorf("pending commands = %v, want none", m.Subprojects["pending"].Commands)
	}
	if _, ok := m.Subprojects["ready"].Commands["shell"]; !ok {
		t.Fatalf("ready shell command missing: %v", m.Subprojects["ready"].Commands)
	}
}

// TestBuildManifest_RemovedBuiltinNameKeepsBareUsage settles TASK-320 item 4, which asked
// whether manifest should emit `dva run clean` instead of `dva clean` for an interaction named
// `clean`. It should not: `clean` stopped being a built-in with the command-surface restructure
// (docs/43), so `dva clean` reaches the interaction through dynamic routing and the bare form is
// the shorter true one. UsageExample's promise (manifest.go) is that running the value invokes
// the entry, and `dva clean` does.
//
// This is pinned rather than left as a comment because the decision is only safe while `clean`
// stays out of the built-in list. Re-registering it would silently turn this usage_example into
// a form that runs a different command, and the downstream consumer that asserts on this value
// (funbricks-elemhant scripts/tests/test-dva-clean-command.sh) would be the first to notice.
func TestBuildManifest_RemovedBuiltinNameKeepsBareUsage(t *testing.T) {
	for _, name := range []string{"clean", "stack", "app", "infra"} {
		c := &config.Config{
			Interaction: map[string]*config.InteractionCommand{
				name: {Description: "project " + name, Command: "echo " + name},
			},
		}

		cmd, ok := buildManifest(c).DynamicCommands[name]
		if !ok {
			t.Fatalf("missing %q in DynamicCommands", name)
		}
		if want := "dva " + name; cmd.UsageExample != want {
			t.Errorf("%s.usage_example = %q, want %q — the built-in was removed, so the bare form routes",
				name, cmd.UsageExample, want)
		}
		if cmd.ShadowedByBuiltin != "" {
			t.Errorf("%s.shadowed_by_builtin = %q, want empty — no built-in of that name exists",
				name, cmd.ShadowedByBuiltin)
		}
	}
}
