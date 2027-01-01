package config

import (
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

// previewTrackerLayers puts one tracker block in each file that may declare it.
var previewTrackerLayers = map[string]func(t *testing.T, block string) *Config{
	"root": func(t *testing.T, block string) *Config {
		return mustLoadTracker(t, block, nil)
	},
	"module": func(t *testing.T, block string) *Config {
		return mustLoadTracker(t, "modules: [report]\n", map[string]string{".sb/dva/report.yml": block})
	},
	"override": func(t *testing.T, block string) *Config {
		return mustLoadTracker(t, "", map[string]string{"dva.override.yml": block})
	},
}

func TestTrackerLayersLoadAValidBlock(t *testing.T) {
	// Without this, a layer that never loads would make the rejection cases meaningless.
	for layer, load := range previewTrackerLayers {
		t.Run(layer, func(t *testing.T) {
			cfg := load(t, trackerGitHubBlock)
			if cfg.Tracker == nil || cfg.Tracker.GitHub == nil {
				t.Fatal("the tracker block was not loaded")
			}
			if err := cfg.Validate(); err != nil {
				t.Errorf("valid block rejected: %v", err)
			}
		})
	}
}

func TestTrackerRejectsInvalidValuesFromEveryLayer(t *testing.T) {
	const rejected = "SYNTHETIC-rejected-value"
	edit := func(block, old, replacement string) string {
		if !strings.Contains(block, old) {
			t.Fatalf("test edit does not apply: %q", old)
		}
		return strings.Replace(block, old, replacement, 1)
	}
	drop := func(block, line string) string { return edit(block, line+"\n", "") }
	event := func(body string) string { return trackerGitHubBlock + "  events:\n    " + body + "\n" }
	commentLine := `    comment: [tool, comment, "{id}"]`

	tests := []struct{ name, block, want string }{
		{"missing project_key", drop(trackerGitHubBlock, "  project_key: payments-api"), "tracker.project_key: is required"},
		{"project_key format", edit(trackerGitHubBlock, "payments-api", rejected), "tracker.project_key: must match"},
		{"label", trackerGitHubBlock + "  labels: [ok, \"" + rejected + ",x\"]\n", "tracker.labels.1:"},
		{"event label", event(`ci_failure: { labels: ["a b"] }`), "tracker.events.ci_failure.labels.0:"},
		{"command placeholder", edit(trackerCommandBlock, "{label}", "{title}"), "tracker.command.find.2: has an unknown placeholder"},
		{"missing provider", drop(trackerGitHubBlock, "  provider: github"), "tracker.provider: is required"},
		{"unknown provider", edit(trackerGitHubBlock, "provider: github", "provider: "+rejected), "tracker.provider: must be one of"},
		{"missing provider block", "tracker:\n  project_key: a\n  provider: github\n", "tracker.github: is required"},
		{"extra provider block", trackerGitHubBlock + "  gitlab: { project: a/b }\n", "tracker.gitlab: is not allowed"},

		{"github repository", drop(trackerGitHubBlock, "    repository: acme/payments"), "tracker.github.repository: is required"},
		{"github token_env", drop(trackerGitHubBlock, "    token_env: DVA_TRACKER_TOKEN"), "tracker.github.token_env: is required"},
		{"github unknown field", trackerGitHubBlock + "    project: a/b\n", "tracker.github.project: unknown field"},
		{"gitlab base_url", drop(trackerGitLabBlock, "    base_url: https://gitlab.example.com"), "tracker.gitlab.base_url: is required"},
		{"gitlab project", drop(trackerGitLabBlock, "    project: platform/payments"), "tracker.gitlab.project: is required"},
		{"gitlab token_env", drop(trackerGitLabBlock, "    token_env: DVA_TRACKER_TOKEN"), "tracker.gitlab.token_env: is required"},
		{"gitlab unknown field", trackerGitLabBlock + "    repository: a/b\n", "tracker.gitlab.repository: unknown field"},
		{"jira base_url", drop(trackerJiraBlock, "    base_url: https://acme.example.com"), "tracker.jira.base_url: is required"},
		{"jira deployment", drop(trackerJiraBlock, "    deployment: cloud"), "tracker.jira.deployment: is required"},
		{"jira project", drop(trackerJiraBlock, "    project: PAY"), "tracker.jira.project: is required"},
		{"jira issue_type", drop(trackerJiraBlock, "    issue_type: Bug"), "tracker.jira.issue_type: is required"},
		{"jira token_env", drop(trackerJiraBlock, "    token_env: DVA_TRACKER_TOKEN"), "tracker.jira.token_env: is required"},
		{"jira unknown field", trackerJiraBlock + "    board: x\n", "tracker.jira.board: unknown field"},
		{"command check", drop(trackerCommandBlock, "    check: [tool, check]"), "tracker.command.check: is required"},
		{"command find", drop(trackerCommandBlock, `    find: [tool, find, "{label}"]`), "tracker.command.find: is required"},
		{"command create", drop(trackerCommandBlock, "    create: [tool, create]"), "tracker.command.create: is required"},
		{"command unknown field", trackerCommandBlock + "    close: [tool]\n", "tracker.command.close: unknown field"},

		{"jira deployment value", edit(trackerJiraBlock, "deployment: cloud", "deployment: "+rejected), "tracker.jira.deployment: must be one of"},
		{"cloud without email_env", drop(trackerJiraBlock, "    email_env: DVA_TRACKER_EMAIL"), "tracker.jira.email_env: is required"},
		{"data_center with email_env", edit(trackerJiraBlock, "deployment: cloud", "deployment: data_center"), "tracker.jira.email_env: is allowed only"},

		{"github timeout", trackerGitHubBlock + "    timeout: 999ms\n", "tracker.github.timeout: must be a duration"},
		{"gitlab timeout", trackerGitLabBlock + "    timeout: 61s\n", "tracker.gitlab.timeout: must be a duration"},
		{"jira timeout", trackerJiraBlock + "    timeout: 61s\n", "tracker.jira.timeout: must be a duration"},
		{"command timeout", trackerCommandBlock + "    timeout: 0s\n", "tracker.command.timeout: must be a duration"},

		{"token_env name", edit(trackerGitHubBlock, "DVA_TRACKER_TOKEN", rejected), "tracker.github.token_env: must match"},
		{"email_env name", edit(trackerJiraBlock, "DVA_TRACKER_EMAIL", rejected), "tracker.jira.email_env: must match"},
		{"command env name", trackerCommandBlock + "    env: [" + rejected + "]\n", "tracker.command.env.0:"},
		{"command secret_env name", trackerCommandBlock + "    secret_env: [" + rejected + "]\n", "tracker.command.secret_env.0:"},
		{"secret_env name", trackerGitHubBlock + "  secret_env: [" + rejected + "]\n", "tracker.secret_env.0:"},
		{"token value", trackerGitHubBlock + "    token: " + rejected + "\n", "tracker.github.token: unknown field"},

		{"github plain http", trackerGitHubBlock + "    base_url: http://github.example.com\n", "tracker.github.base_url: must use https"},
		{"gitlab plain http", edit(trackerGitLabBlock, "https://", "http://"), "tracker.gitlab.base_url: must use https"},
		{"jira plain http", edit(trackerJiraBlock, "https://", "http://"), "tracker.jira.base_url: must use https"},

		{"empty profiles", event("ci_failure: { enabled: true, profiles: [] }"), "tracker.events.ci_failure.profiles: is required"},
		{"undeclared profile", event("ci_failure: { enabled: true, profiles: [" + rejected + "] }"), "tracker.events.ci_failure.profiles.0: names a profile"},
		{"items below", trackerGitHubBlock + "  limits: { max_items_per_run: 0 }\n", "tracker.limits.max_items_per_run: must be between"},
		{"items above", trackerGitHubBlock + "  limits: { max_items_per_run: 51 }\n", "tracker.limits.max_items_per_run: must be between"},
		{"log lines below", event("ci_failure: { log_excerpt: { max_lines: -1 } }"), "max_lines: must be between"},
		{"log lines above", event("ci_failure: { log_excerpt: { max_lines: 201 } }"), "max_lines: must be between"},

		{"command reopen", trackerCommandBlock + "  dedupe: { on_closed: reopen }\n", "reopen needs tracker.command.reopen"},
		{"jira reopen", trackerJiraBlock + "  dedupe: { on_closed: reopen }\n", "reopen needs tracker.jira.reopen_transition"},
		{"comment policy", drop(trackerCommandBlock, commentLine), "need tracker.command.comment"},
		// on_open: silent leaves reopen as the only policy that needs the comment command.
		{
			"reopen without comment",
			drop(trackerCommandBlock, commentLine) + "    reopen: [tool, reopen, \"{id}\"]\n  dedupe: { on_open: silent, on_closed: reopen }\n",
			"need tracker.command.comment",
		},

		{"ci enabled string", event(`ci_failure: { enabled: "true", profiles: [full] }`), "tracker.events.ci_failure.enabled: must be a YAML boolean"},
		{"validate enabled string", event(`validate: { enabled: "true" }`), "tracker.events.validate.enabled: must be a YAML boolean"},
		{"doctor enabled string", event(`doctor: { enabled: "true" }`), "tracker.events.doctor.enabled: must be a YAML boolean"},
		{"ci include_message string", event(`ci_failure: { include_message: "false" }`), "tracker.events.ci_failure.include_message: must be a YAML boolean"},
		{"validate include_message string", event(`validate: { include_message: "false" }`), "tracker.events.validate.include_message: must be a YAML boolean"},
		{"doctor include_message string", event(`doctor: { include_message: "false" }`), "tracker.events.doctor.include_message: must be a YAML boolean"},
		{"include_warnings string", event(`validate: { include_warnings: "` + rejected + `" }`), "tracker.events.validate.include_warnings: must be a YAML boolean"},
		{"insecure_http string", trackerGitLabBlock + "    insecure_http: \"true\"\n", "tracker.gitlab.insecure_http: must be a YAML boolean"},

		{"unknown top key", trackerGitHubBlock + "  assignee: x\n", "tracker.assignee: unknown field"},
		{"unknown event", event("deploy: { enabled: true }"), "tracker.events.deploy: unknown field"},
		{"unknown event key", event("doctor: { profiles: [full] }"), "tracker.events.doctor.profiles: unknown field"},
		{"unknown deep key", event("ci_failure: { log_excerpt: { lines: 3 } }"), "tracker.events.ci_failure.log_excerpt.lines: unknown field"},
	}
	for layer, load := range previewTrackerLayers {
		t.Run(layer, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					cfg := load(t, tt.block)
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
		})
	}
}

func TestTrackerModuleAndOverrideDeepMerge(t *testing.T) {
	root := trackerGitHubBlock + `    timeout: 5s
  labels: [root]
  dedupe: { on_open: silent, on_closed: new }
  limits: { max_items_per_run: 5 }
  events:
    ci_failure: { enabled: true, profiles: [full], include_message: true }
    validate: { enabled: true, include_warnings: true }
modules: [report]
`
	files := map[string]string{".sb/dva/report.yml": `tracker:
  github: { repository: acme/module }
  labels: [module, area]
  dedupe: { on_closed: reopen }
  limits: { max_items_per_run: 7 }
  events:
    ci_failure: { log_excerpt: { max_lines: 20 } }
    doctor: { enabled: true }
`}
	load := func(t *testing.T) *TrackerConfig {
		t.Helper()
		cfg := mustLoadTracker(t, root, files)
		if err := cfg.Validate(); err != nil {
			t.Fatalf("merged block rejected: %v", err)
		}
		return cfg.Tracker
	}
	// These keys are set only in the root file or only in the module.
	checkInherited := func(t *testing.T, tr *TrackerConfig) {
		t.Helper()
		if tr.ProjectKey != "payments-api" || tr.Provider != TrackerProviderGitHub {
			t.Errorf("project_key, provider = %q, %q", tr.ProjectKey, tr.Provider)
		}
		if tr.GitHub.TokenEnv != "DVA_TRACKER_TOKEN" || tr.GitHub.Timeout != "5s" {
			t.Errorf("github = %+v, want the root token_env and timeout", *tr.GitHub)
		}
		if tr.OnOpenPolicy() != TrackerOnOpenSilent || tr.OnClosedPolicy() != TrackerOnClosedReopen {
			t.Errorf("dedupe = %s, %s", tr.OnOpenPolicy(), tr.OnClosedPolicy())
		}
		ci, validate, doctor := tr.CIFailureEvent(), tr.ValidateEvent(), tr.DoctorEvent()
		if ci.Enabled == nil || !*ci.Enabled || !slices.Equal(ci.Profiles, []string{"full"}) || ci.MaxLogLines() != 20 {
			t.Errorf("ci_failure = %+v, want the root keys and the module max_lines", ci)
		}
		if validate.Enabled == nil || !*validate.Enabled || doctor.Enabled == nil || !*doctor.Enabled {
			t.Error("the root validate event or the module doctor event was lost")
		}
	}

	t.Run("module over root", func(t *testing.T) {
		tr := load(t)
		checkInherited(t, tr)
		if tr.GitHub.Repository != "acme/module" || tr.MaxItemsPerRun() != 7 {
			t.Errorf("repository, limit = %q, %d, want the module values", tr.GitHub.Repository, tr.MaxItemsPerRun())
		}
		if !slices.Equal(tr.Labels, []string{"module", "area"}) {
			t.Errorf("labels = %v, want the module list alone", tr.Labels)
		}
	})
	t.Run("override over module", func(t *testing.T) {
		files["dva.override.yml"] = `tracker:
  github: { repository: me/fork }
  labels: [local]
  limits: { max_items_per_run: 9 }
  events:
    ci_failure: { include_message: false }
    validate: { include_warnings: false }
`
		tr := load(t)
		checkInherited(t, tr)
		if tr.GitHub.Repository != "me/fork" || tr.MaxItemsPerRun() != 9 {
			t.Errorf("repository, limit = %q, %d, want the override values", tr.GitHub.Repository, tr.MaxItemsPerRun())
		}
		if !slices.Equal(tr.Labels, []string{"local"}) {
			t.Errorf("labels = %v, want the override list alone", tr.Labels)
		}
		if message := tr.CIFailureEvent().IncludeMessage; message == nil || *message {
			t.Error("include_message: false did not override true")
		}
		if warnings := tr.ValidateEvent().IncludeWarnings; warnings == nil || *warnings {
			t.Error("include_warnings: false did not override true")
		}
	})
}

func TestTrackerValidationUsesNoEnvironmentValueAndNoNetwork(t *testing.T) {
	const token, email = "DVA_PREVIEW_TOKEN", "DVA_PREVIEW_EMAIL"
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("validation sent %s %s", r.Method, r.URL.Path)
	}))
	defer server.Close()

	valid := strings.NewReplacer(
		"https://acme.example.com", server.URL,
		"DVA_TRACKER_TOKEN", token,
		"DVA_TRACKER_EMAIL", email).Replace(trackerJiraBlock)
	for _, tt := range []struct {
		name, block string
		valid       bool
	}{
		{"valid", valid, true},
		{"invalid", valid + "    timeout: 61s\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			check := func() string {
				cfg := mustLoadTracker(t, tt.block, nil)
				if err := cfg.Validate(); (err == nil) != tt.valid {
					t.Errorf("Validate() = %v, want valid %v", err, tt.valid)
				}
				return joinErrors(cfg.ValidateTracker())
			}
			const value = "SYNTHETIC-env-value"
			t.Setenv(token, value)
			t.Setenv(email, value)
			set := check()
			for _, name := range []string{token, email} {
				// t.Setenv above restores the variable when the test ends.
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}
			unset := check()
			if set != unset {
				t.Errorf("errors depend on the environment:\nset:   %q\nunset: %q", set, unset)
			}
			if strings.Contains(set, value) {
				t.Errorf("errors show an environment value: %q", set)
			}
			if (set == "") != tt.valid {
				t.Errorf("ValidateTracker() = %q, want valid %v", set, tt.valid)
			}
		})
	}
}
