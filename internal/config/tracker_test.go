package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const trackerCIBase = `
ci:
  profiles:
    full:
      steps:
        - name: test
          run: "true"
`

// One valid block per provider. The invalid cases are single edits of these.
const (
	trackerGitHubBlock = `tracker:
  project_key: payments-api
  provider: github
  github:
    repository: acme/payments
    token_env: DVA_TRACKER_TOKEN
`
	trackerGitLabBlock = `tracker:
  project_key: payments-api
  provider: gitlab
  gitlab:
    base_url: https://gitlab.example.com
    project: platform/payments
    token_env: DVA_TRACKER_TOKEN
`
	trackerJiraBlock = `tracker:
  project_key: payments-api
  provider: jira
  jira:
    base_url: https://acme.example.com
    deployment: cloud
    project: PAY
    issue_type: Bug
    token_env: DVA_TRACKER_TOKEN
    email_env: DVA_TRACKER_EMAIL
`
	trackerCommandBlock = `tracker:
  project_key: payments-api
  provider: command
  command:
    check: [tool, check]
    find: [tool, find, "{label}"]
    create: [tool, create]
    comment: [tool, comment, "{id}"]
`
)

// loadTracker loads base plus the tracker block, with optional extra files, and returns the
// load error or the config.
func loadTracker(t *testing.T, tracker string, files map[string]string) (*Config, error) {
	t.Helper()
	dir := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write(FileName, trackerCIBase+tracker)
	for name, content := range files {
		write(name, content)
	}
	return Load(dir)
}

func mustLoadTracker(t *testing.T, tracker string, files map[string]string) *Config {
	t.Helper()
	cfg, err := loadTracker(t, tracker, files)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	return cfg
}

func joinErrors(errs []error) string {
	lines := make([]string, len(errs))
	for i, err := range errs {
		lines[i] = err.Error()
	}
	return strings.Join(lines, "\n")
}

func TestTrackerAcceptsEachProvider(t *testing.T) {
	tests := map[string]string{
		"github":            trackerGitHubBlock,
		"gitlab":            trackerGitLabBlock,
		"gitlab numeric id": strings.Replace(trackerGitLabBlock, "platform/payments", "4321", 1),
		"jira cloud":        trackerJiraBlock,
		"jira data center": strings.NewReplacer(
			"deployment: cloud", "deployment: data_center",
			"    email_env: DVA_TRACKER_EMAIL\n", "").Replace(trackerJiraBlock),
		"command":       trackerCommandBlock,
		"loopback http": strings.Replace(trackerGitLabBlock, "https://gitlab.example.com", "http://127.0.0.1:8080", 1),
		"insecure http": strings.Replace(trackerGitLabBlock, "https://gitlab.example.com", "http://gitlab.example.com", 1) + "    insecure_http: true\n",
		"silent command without comment": strings.Replace(trackerCommandBlock, `    comment: [tool, comment, "{id}"]`+"\n", "", 1) +
			"  dedupe: { on_open: silent }\n",
		"all events": trackerGitHubBlock + `  labels: [dva, "area:ci"]
  dedupe: { on_open: silent, on_closed: reopen }
  limits: { max_items_per_run: 50 }
  events:
    ci_failure:
      enabled: true
      profiles: [full]
      labels: [ci]
      include_message: true
      log_excerpt: { max_lines: 200 }
    validate: { enabled: true, include_warnings: true, include_message: true }
    doctor: { enabled: true, include_message: true }
`,
	}
	for name, block := range tests {
		t.Run(name, func(t *testing.T) {
			if err := mustLoadTracker(t, block, nil).Validate(); err != nil {
				t.Fatalf("valid tracker block rejected: %v", err)
			}
		})
	}
}

func TestTrackerRejectsInvalidDeclarations(t *testing.T) {
	const rejected = "SYNTHETIC-rejected-value"
	drop := func(block, line string) string {
		if !strings.Contains(block, line+"\n") {
			t.Fatalf("test edit does not apply: %q", line)
		}
		return strings.Replace(block, line+"\n", "", 1)
	}
	swap := func(block, old, new string) string {
		if !strings.Contains(block, old) {
			t.Fatalf("test edit does not apply: %q", old)
		}
		return strings.Replace(block, old, new, 1)
	}
	event := func(body string) string { return trackerGitHubBlock + "  events:\n" + body }

	tests := []struct{ name, block, want string }{
		{"missing project_key", drop(trackerGitHubBlock, "  project_key: payments-api"), "tracker.project_key: is required"},
		{"project_key format", swap(trackerGitHubBlock, "payments-api", rejected), "tracker.project_key: must match"},
		{"label rule", trackerGitHubBlock + "  labels: [ok, \"" + rejected + ",x\"]\n", "tracker.labels.1:"},
		{"label length", trackerGitHubBlock + "  labels: [" + strings.Repeat("a", 51) + "]\n", "tracker.labels.0:"},
		{"event label rule", event("    ci_failure: { labels: [\"a b\"] }\n"), "tracker.events.ci_failure.labels.0:"},
		{"unknown placeholder", swap(trackerCommandBlock, "{label}", "{title}"), "tracker.command.find.2: has an unknown placeholder"},
		{"missing provider", drop(trackerGitHubBlock, "  provider: github"), "tracker.provider: is required"},
		{"unknown provider", swap(trackerGitHubBlock, "provider: github", "provider: "+rejected), "tracker.provider: must be one of"},
		{"missing provider block", "tracker:\n  project_key: a\n  provider: github\n", "tracker.github: is required"},
		{"extra provider block", trackerGitHubBlock + "  gitlab: { project: a/b }\n", "tracker.gitlab: is not allowed"},

		{"github missing repository", drop(trackerGitHubBlock, "    repository: acme/payments"), "tracker.github.repository: is required"},
		{"github missing token_env", drop(trackerGitHubBlock, "    token_env: DVA_TRACKER_TOKEN"), "tracker.github.token_env: is required"},
		{"github unknown field", trackerGitHubBlock + "    project: a/b\n", "tracker.github.project: unknown field"},
		{"github repository shape", swap(trackerGitHubBlock, "acme/payments", rejected), "tracker.github.repository: must match"},
		{"gitlab missing base_url", drop(trackerGitLabBlock, "    base_url: https://gitlab.example.com"), "tracker.gitlab.base_url: is required"},
		{"gitlab missing project", drop(trackerGitLabBlock, "    project: platform/payments"), "tracker.gitlab.project: is required"},
		{"gitlab missing token_env", drop(trackerGitLabBlock, "    token_env: DVA_TRACKER_TOKEN"), "tracker.gitlab.token_env: is required"},
		{"gitlab unknown field", trackerGitLabBlock + "    repository: a/b\n", "tracker.gitlab.repository: unknown field"},
		{"jira missing base_url", drop(trackerJiraBlock, "    base_url: https://acme.example.com"), "tracker.jira.base_url: is required"},
		{"jira missing deployment", drop(trackerJiraBlock, "    deployment: cloud"), "tracker.jira.deployment: is required"},
		{"jira missing project", drop(trackerJiraBlock, "    project: PAY"), "tracker.jira.project: is required"},
		{"jira missing issue_type", drop(trackerJiraBlock, "    issue_type: Bug"), "tracker.jira.issue_type: is required"},
		{"jira missing token_env", drop(trackerJiraBlock, "    token_env: DVA_TRACKER_TOKEN"), "tracker.jira.token_env: is required"},
		{"jira unknown field", trackerJiraBlock + "    board: x\n", "tracker.jira.board: unknown field"},
		{"jira deployment value", swap(trackerJiraBlock, "deployment: cloud", "deployment: "+rejected), "tracker.jira.deployment: must be one of"},
		{"jira cloud without email_env", drop(trackerJiraBlock, "    email_env: DVA_TRACKER_EMAIL"), "tracker.jira.email_env: is required"},
		{"jira data_center with email_env", swap(trackerJiraBlock, "deployment: cloud", "deployment: data_center"), "tracker.jira.email_env: is allowed only"},
		{"command missing check", drop(trackerCommandBlock, "    check: [tool, check]"), "tracker.command.check: is required"},
		{"command missing find", drop(trackerCommandBlock, `    find: [tool, find, "{label}"]`), "tracker.command.find: is required"},
		{"command missing create", drop(trackerCommandBlock, "    create: [tool, create]"), "tracker.command.create: is required"},
		{"command unknown field", trackerCommandBlock + "    close: [tool]\n", "tracker.command.close: unknown field"},
		{"command blank program", swap(trackerCommandBlock, "check: [tool, check]", `check: [""]`), "tracker.command.check.0: must name a program"},

		{"timeout below range", trackerGitHubBlock + "    timeout: 999ms\n", "tracker.github.timeout: must be a duration"},
		{"timeout above range", trackerGitLabBlock + "    timeout: 61s\n", "tracker.gitlab.timeout: must be a duration"},
		{"timeout not a duration", trackerCommandBlock + "    timeout: " + rejected + "\n", "tracker.command.timeout: must be a duration"},
		{"env name", swap(trackerGitHubBlock, "DVA_TRACKER_TOKEN", rejected), "tracker.github.token_env: must match"},
		{"command env name", trackerCommandBlock + "    secret_env: [1BAD]\n", "tracker.command.secret_env.0:"},
		{"token value key", trackerGitHubBlock + "    token: " + rejected + "\n", "tracker.github.token: unknown field"},
		{"plain http", swap(trackerGitLabBlock, "https://", "http://"), "tracker.gitlab.base_url: must use https"},
		{"base_url credentials", swap(trackerGitLabBlock, "https://", "https://user:"+rejected+"@"), "tracker.gitlab.base_url: must not contain credentials"},
		{"base_url scheme", swap(trackerGitLabBlock, "https://", "ftp://"), "tracker.gitlab.base_url: must be an absolute"},

		{"empty profiles", event("    ci_failure: { enabled: true }\n"), "tracker.events.ci_failure.profiles: is required"},
		{"undeclared profile", event("    ci_failure: { enabled: true, profiles: [" + rejected + "] }\n"), "tracker.events.ci_failure.profiles.0: names a profile"},
		{"max items zero", trackerGitHubBlock + "  limits: { max_items_per_run: 0 }\n", "tracker.limits.max_items_per_run: must be between"},
		{"max items above", trackerGitHubBlock + "  limits: { max_items_per_run: 51 }\n", "tracker.limits.max_items_per_run: must be between"},
		{"log lines above", event("    ci_failure: { log_excerpt: { max_lines: 201 } }\n"), "max_lines: must be between"},
		{"log lines negative", event("    ci_failure: { log_excerpt: { max_lines: -1 } }\n"), "max_lines: must be between"},
		{"on_open value", trackerGitHubBlock + "  dedupe: { on_open: " + rejected + " }\n", "tracker.dedupe.on_open: must be one of"},
		{"on_closed value", trackerGitHubBlock + "  dedupe: { on_closed: " + rejected + " }\n", "tracker.dedupe.on_closed: must be one of"},
		{"reopen without command reopen", trackerCommandBlock + "  dedupe: { on_closed: reopen }\n", "reopen needs tracker.command.reopen"},
		{"reopen without jira transition", trackerJiraBlock + "  dedupe: { on_closed: reopen }\n", "reopen needs tracker.jira.reopen_transition"},
		{"default comment without command comment", drop(trackerCommandBlock, `    comment: [tool, comment, "{id}"]`), "need tracker.command.comment"},

		{"string enabled", event("    validate: { enabled: \"true\" }\n"), "tracker.events.validate.enabled: must be a YAML boolean"},
		{"yes enabled", event("    doctor: { enabled: yes }\n"), "tracker.events.doctor.enabled: must be a YAML boolean"},
		{"string include_message", event("    ci_failure: { include_message: \"" + rejected + "\" }\n"), "include_message: must be a YAML boolean"},
		{"string include_warnings", event("    validate: { include_warnings: \"false\" }\n"), "include_warnings: must be a YAML boolean"},
		{"string insecure_http", trackerGitLabBlock + "    insecure_http: \"true\"\n", "tracker.gitlab.insecure_http: must be a YAML boolean"},
		{"unknown top key", trackerGitHubBlock + "  assignee: x\n", "tracker.assignee: unknown field"},
		{"unknown nested key", event("    ci_failure: { log_excerpt: { lines: 3 } }\n"), "tracker.events.ci_failure.log_excerpt.lines: unknown field"},
		{"value-like key is not repeated", trackerGitHubBlock + "  \"" + rejected + "\": x\n", "tracker: 1 unknown field(s)"},
		{"scalar block", "tracker: " + rejected + "\n", "tracker: must be a mapping"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := mustLoadTracker(t, tt.block, nil)
			got := joinErrors(cfg.ValidateTracker())
			if !strings.Contains(got, tt.want) {
				t.Errorf("ValidateTracker() = %q, want it to contain %q", got, tt.want)
			}
			if strings.Contains(got, rejected) {
				t.Errorf("message repeats the rejected value: %q", got)
			}
			if err := cfg.Validate(); err == nil {
				t.Error("Validate() accepted the block")
			}
		})
	}
}

// The JSON schema reads only the root file, so these rely on the decoder's own checks.
func TestTrackerRejectsShapeErrorsFromModuleAndOverride(t *testing.T) {
	const bad = `tracker:
  events:
    validate: { enabled: "true", colour: red }
`
	for name, files := range map[string]map[string]string{
		"module":   {".sb/dva/report.yml": bad},
		"override": {"dva.override.yml": bad},
	} {
		t.Run(name, func(t *testing.T) {
			block := trackerGitHubBlock + "  events:\n    validate: { enabled: false }\n"
			if name == "module" {
				block += "modules: [report]\n"
			}
			cfg := mustLoadTracker(t, block, files)
			got := joinErrors(cfg.ValidateTracker())
			for _, want := range []string{
				"tracker.events.validate.enabled: must be a YAML boolean",
				"tracker.events.validate.colour: unknown field",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("errors = %q, want %q", got, want)
				}
			}
			if enabled := cfg.Tracker.ValidateEvent().Enabled; enabled == nil || *enabled {
				t.Error("a rejected boolean must not enable the event")
			}
		})
	}
}

func TestTrackerOverrideDeepMerges(t *testing.T) {
	block := trackerGitHubBlock + `  labels: [dva, base]
  events:
    ci_failure:
      enabled: true
      profiles: [full]
      include_message: true
      log_excerpt: { max_lines: 200 }
    doctor: { enabled: true }
`
	cfg := mustLoadTracker(t, block, map[string]string{"dva.override.yml": `tracker:
  labels: [local]
  github: { repository: me/fork }
  events:
    ci_failure:
      include_message: false
      log_excerpt: { max_lines: 0 }
`})
	if err := cfg.Validate(); err != nil {
		t.Fatalf("merged block rejected: %v", err)
	}
	tr := cfg.Tracker
	if tr.GitHub.Repository != "me/fork" || tr.GitHub.TokenEnv != "DVA_TRACKER_TOKEN" {
		t.Errorf("github = %+v, want the overridden repository and the inherited token_env", *tr.GitHub)
	}
	if !slices.Equal(tr.Labels, []string{"local"}) {
		t.Errorf("labels = %v, want the override list alone", tr.Labels)
	}
	event := tr.CIFailureEvent()
	if event.IncludeMessage == nil || *event.IncludeMessage {
		t.Error("include_message: false did not override true")
	}
	if event.MaxLogLines() != 0 {
		t.Errorf("max_lines = %d, want 0 over 200", event.MaxLogLines())
	}
	if event.Enabled == nil || !*event.Enabled || !slices.Equal(event.Profiles, []string{"full"}) {
		t.Errorf("ci_failure = %+v, want the undeclared keys inherited", event)
	}
	if doctor := tr.DoctorEvent(); doctor.Enabled == nil || !*doctor.Enabled {
		t.Error("the untouched doctor event was lost")
	}
}

func TestTrackerSecretNamesSurviveMerge(t *testing.T) {
	cfg := mustLoadTracker(t, trackerGitHubBlock+"  secret_env: [BASE_PIN]\n", map[string]string{"dva.override.yml": `tracker:
  secret_env: [LOCAL_PIN]
  github: { token_env: LOCAL_TRACKER_TOKEN }
`})
	if got := cfg.Tracker.SecretEnv; !slices.Equal(got, []string{"LOCAL_PIN"}) {
		t.Errorf("SecretEnv = %v, want the override list alone", got)
	}
	want := []string{"BASE_PIN", "DVA_TRACKER_TOKEN", "LOCAL_PIN", "LOCAL_TRACKER_TOKEN"}
	if got := cfg.Tracker.SecretEnvNames(); !slices.Equal(got, want) {
		t.Errorf("SecretEnvNames() = %v, want %v", got, want)
	}
}

func TestTrackerProviderCannotBeOverridden(t *testing.T) {
	for name, tt := range map[string]struct {
		files map[string]string
		block string
	}{
		"override": {map[string]string{"dva.override.yml": "tracker:\n  provider: gitlab\n"}, trackerGitHubBlock},
		"module":   {map[string]string{".sb/dva/report.yml": "tracker:\n  provider: gitlab\n"}, trackerGitHubBlock + "modules: [report]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadTracker(t, tt.block, tt.files)
			if err == nil || !strings.Contains(err.Error(), "cannot override tracker.provider") {
				t.Fatalf("err = %v, want the restricted-field error", err)
			}
		})
	}
}

func TestTrackerProviderOverrideErrorHidesUnknownValue(t *testing.T) {
	_, err := loadTracker(t, trackerGitHubBlock, map[string]string{
		"dva.override.yml": "tracker:\n  provider: SYNTHETIC-pasted-token\n",
	})
	if err == nil || strings.Contains(err.Error(), "SYNTHETIC") {
		t.Fatalf("err = %v, want an error without the value", err)
	}
}

func TestTrackerDefaults(t *testing.T) {
	var none *TrackerConfig
	if none.MaxItemsPerRun() != 5 || none.OnOpenPolicy() != "comment" || none.OnClosedPolicy() != "new" {
		t.Error("nil tracker config does not return the documented defaults")
	}
	cfg := mustLoadTracker(t, trackerCommandBlock+"    secret_env: [TOOL_AUTH]\n", nil)
	if got := cfg.Tracker.SecretEnvNames(); !slices.Equal(got, []string{"TOOL_AUTH"}) {
		t.Errorf("SecretEnvNames() = %v", got)
	}
	// The top-level list works with a provider that has no list of its own, and merges.
	cfg = mustLoadTracker(t, trackerGitHubBlock+"  secret_env: [SAMPLE_PIN]\n", nil)
	if got := cfg.Tracker.SecretEnvNames(); !slices.Contains(got, "SAMPLE_PIN") || len(got) != 2 {
		t.Errorf("SecretEnvNames() = %v, want the token variable and SAMPLE_PIN", got)
	}
	jira := mustLoadTracker(t, trackerJiraBlock, nil)
	if got := jira.Tracker.SecretEnvNames(); !slices.Contains(got, "DVA_TRACKER_EMAIL") {
		t.Errorf("SecretEnvNames() = %v, want the Jira account email", got)
	}
	cfg.Tracker.SecretEnv = []string{"synthetic pasted value"}
	problems := fmt.Sprint(cfg.ValidateTracker())
	if !strings.Contains(problems, "tracker.secret_env.0") || strings.Contains(problems, "pasted") {
		t.Errorf("problems = %s, want the field without its value", problems)
	}
	if cfg.Tracker.CIFailureEvent().Enabled != nil {
		t.Error("events must be off unless declared")
	}
}

func TestSopsEnvValuesReturnsOnlyEncryptedEntries(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		FileName: "env_file:\n  - {path: plain.env}\n  - {path: sealed.env, sops_source: sealed.enc.env}\n",
		// The first value of A is replaced, but it is still a value of the sealed file.
		// The second sealed value is interpolated, so both of its spellings are secret.
		"plain.env":  "TRACKER_TEST_PLAIN=visible-value\n",
		"sealed.env": "TRACKER_TEST_A=synthetic-old\nTRACKER_TEST_A=synthetic-one\nTRACKER_TEST_B=x-${TRACKER_TEST_A}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	env := cfg.EnvFileScope()
	got := cfg.SopsEnvValues(ApplyEnvFiles(cfg.EnvFile, dir, env), env)
	slices.Sort(got)
	want := []string{"synthetic-old", "synthetic-one", "x-${TRACKER_TEST_A}", "x-synthetic-one"}
	if !slices.Equal(got, want) {
		t.Errorf("SopsEnvValues() = %q, want %q", got, want)
	}
}

func TestTrackerEventAcceptsAStandardEntrypoint(t *testing.T) {
	event := &TrackerCIFailureEvent{Enabled: new(bool), Profiles: []string{"full", "extra", "commit"}}
	*event.Enabled = true
	c := &Config{
		Tracker: &TrackerConfig{Events: &TrackerEventsConfig{CIFailure: event}},
		CI:      &CIConfig{Full: &CIProfile{}, Profiles: map[string]CIProfile{"extra": {}}},
	}
	problems := fmt.Sprint(c.ValidateTracker())
	for i, declared := range []bool{true, true, false} {
		if strings.Contains(problems, fmt.Sprintf("ci_failure.profiles.%d", i)) == declared {
			t.Errorf("profiles.%d: declared = %v, problems = %s", i, declared, problems)
		}
	}
}
