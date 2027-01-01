package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

const (
	trackerTestRunID  = "0123456789abcdef0123456789abcdef"
	trackerTestSecret = "synthetic-tracker-value-1"
)

const trackerTestEvents = `  events:
    ci_failure:
      enabled: true
      profiles: [full]
      labels: [ci-failure]
      include_message: true
      log_excerpt: {max_lines: 5}
    validate: {enabled: true, include_warnings: true, include_message: true}
    doctor: {enabled: true, include_message: true}
`

const trackerTestCI = `ci:
  profiles:
    full:
      timeout: 1m
      steps:
        - {name: unit, run: "true"}
`

// trackerTestConfig writes a config whose tracker is a server that fails the test when it is
// contacted.
func trackerTestConfig(t *testing.T, events, rest string) *config.Config {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("preview contacted the tracker")
	}))
	t.Cleanup(server.Close)
	t.Setenv("DVA_TEST_TRACKER_TOKEN", trackerTestSecret)
	dir := t.TempDir()
	text := fmt.Sprintf(`tracker:
  project_key: sample-api
  provider: gitlab
  gitlab:
    base_url: %s
    insecure_http: true
    project: group/sample
    token_env: DVA_TEST_TRACKER_TOKEN
  labels: [dva]
%s%s`, server.URL, events, rest)
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir, config.CollectEntryProblems())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func stubTrackerRun(t *testing.T, run cirun.Report, log string, logErr error) {
	t.Helper()
	oldRun, oldLog := readTrackerRun, readTrackerLog
	t.Cleanup(func() { readTrackerRun, readTrackerLog = oldRun, oldLog })
	readTrackerRun = func(context.Context, string) (cirun.Report, error) { return run, nil }
	readTrackerLog = func(string) ([]byte, error) { return []byte(log), logErr }
}

func failedTrackerRun(root string) cirun.Report {
	dirty := false
	return cirun.Report{
		ID: trackerTestRunID, Root: root, Profile: "full", Status: "failed", Error: "exit status 2",
		FinishedAt:  time.Date(2026, 12, 8, 1, 2, 3, 0, time.UTC),
		Attestation: cirun.Attestation{Available: true, Commit: strings.Repeat("a", 40), Dirty: &dirty},
		Steps: []cirun.StepReport{
			{Name: "lint", Status: "passed"},
			{Name: "unit", Status: "failed", Error: "exit status 2"},
			{Name: "slow", Status: "timed_out", Error: "context deadline exceeded"},
			{Name: "later", Status: "skipped"},
		},
	}
}

func trackerPreviewText(t *testing.T, c *config.Config, run func() error) string {
	t.Helper()
	withEnvPolicyGlobals(t, c, false)
	var err error
	out := captureStdout(t, func() { err = run() })
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func trackerPreviewJSON(t *testing.T, c *config.Config, run func() error) trackerPreviewReport {
	t.Helper()
	withEnvPolicyGlobals(t, c, true)
	var err error
	out := captureStdout(t, func() { err = run() })
	if err != nil {
		t.Fatal(err)
	}
	var report trackerPreviewReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("stdout is not one JSON document: %v\n%s", err, out)
	}
	if report.Redaction != trackerPreviewNotice {
		t.Errorf("redaction = %q", report.Redaction)
	}
	return report
}

func TestTrackerPreviewCIText(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI)
	stubTrackerRun(t, failedTrackerRun(c.FileDir()), "ok\nleaked "+trackerTestSecret+" here\n", nil)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID[:8]) })

	if first, _, _ := strings.Cut(out, "\n"); first != trackerPreviewNotice {
		t.Errorf("first line = %q", first)
	}
	for _, want := range []string{
		"item 1/2: preview", "item 2/2: preview",
		"title: [dva] sample-api ci full unit: failed",
		"title: [dva] sample-api ci full slow: timed_out",
		"labels: dva, ci-failure, dva-fp-v1-", "exit code: 2", "run: " + trackerTestRunID,
		"commit: " + strings.Repeat("a", 40), "\ndva-fingerprint: v1-", "run log tail (all steps)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	for _, reject := range []string{trackerTestSecret, c.FileDir(), "lint", "later"} {
		if strings.Contains(out, reject) {
			t.Errorf("output holds %q", reject)
		}
	}
}

func TestTrackerPreviewCIJSONAndLimit(t *testing.T) {
	c := trackerTestConfig(t, "  limits: {max_items_per_run: 1}\n"+trackerTestEvents, trackerTestCI)
	stubTrackerRun(t, failedTrackerRun(c.FileDir()), "", errors.New("open /synthetic/private/path"))
	report := trackerPreviewJSON(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if len(report.Items) != 2 || report.Items[0].Result != trackerResultPreview || report.Items[1].Result != trackerResultLimit {
		t.Fatalf("items = %+v", report.Items)
	}
	if item := report.Items[0]; !strings.HasSuffix(item.Body, tracker.Marker(item.Fingerprint)) || !slices.Contains(item.Labels, item.Label) {
		t.Errorf("item = %+v", item)
	}
	if notes := strings.Join(report.Notes, "\n"); !strings.Contains(notes, "run log could not be read") || strings.Contains(notes, "/synthetic") {
		t.Errorf("notes = %q", notes)
	}
}

func TestTrackerCIProblems(t *testing.T) {
	step := func(name, status string) cirun.StepReport { return cirun.StepReport{Name: name, Status: status} }
	for _, tc := range []struct {
		name, status string
		steps        []cirun.StepReport
		want         []string
	}{
		{"passed run", "passed", []cirun.StepReport{step("a", "passed")}, nil},
		{"canceled run", "canceled", []cirun.StepReport{step("a", "failed")}, nil},
		{"failed steps only", "failed", []cirun.StepReport{step("a", "failed"), step("b", "timed_out"), step("c", "canceled")}, []string{"a failed", "b timed_out"}},
		{"profile deadline", "timed_out", []cirun.StepReport{step("a", "failed"), step("b", "timed_out")}, []string{" timed_out", "a failed"}},
		{"no failed step", "failed", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, p := range trackerCIProblems(cirun.Report{Status: tc.status, Steps: tc.steps}) {
				got = append(got, p.Step+" "+p.Status)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("problems = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTrackerPreviewCIWithholdsExcerptsOfAnotherCheckout(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI)
	run := failedTrackerRun(t.TempDir())
	run.Steps[1].Error = "synthetic step message"
	stubTrackerRun(t, run, "synthetic log line", nil)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if !strings.Contains(out, "note: excerpts are withheld: ") || !strings.Contains(out, tracker.Withheld) {
		t.Errorf("no withheld notice:\n%s", out)
	}
	if strings.Contains(out, "synthetic step message") || strings.Contains(out, "synthetic log line") {
		t.Errorf("an excerpt was shown:\n%s", out)
	}
}

func TestTrackerPreviewWithholdsExcerptsWhenEnvInputIsMissing(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+"env_file:\n  - {path: absent.env, required: true}\n")
	run := failedTrackerRun(c.FileDir())
	run.Steps[1].Error = "synthetic step message"
	stubTrackerRun(t, run, "", nil)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if !strings.Contains(out, "an environment input could not be read") || strings.Contains(out, "synthetic step message") {
		t.Errorf("excerpts were not withheld:\n%s", out)
	}
}

func TestTrackerPreviewDropsAPartlyReadLog(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI)
	stubTrackerRun(t, failedTrackerRun(c.FileDir()), "synthetic partial line\n", errors.New("unexpected EOF"))
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if !strings.Contains(out, "run log could not be read") || strings.Contains(out, "synthetic partial line") {
		t.Errorf("the partial log was not dropped:\n%s", out)
	}
}

func TestTrackerSecretsIncludeFilesExcludedFromCI(t *testing.T) {
	// Neither file decides the variable: ci.env replaces local.env, and the process replaces both.
	t.Setenv("DVA_TEST_SAMPLE_SECRET", "synthetic-process-value")
	dir := trackerTestConfig(t, "", "env_file:\n  - {path: local.env, include_in_ci: false}\n  - ci.env\n").FileDir()
	for name, value := range map[string]string{"ci.env": "synthetic-ci-value", "local.env": "synthetic-local-value"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("DVA_TEST_SAMPLE_SECRET="+value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := config.Load(dir, config.ForCI())
	if err != nil {
		t.Fatal(err)
	}
	got := collectTrackerSecrets(c).values
	for _, want := range []string{"synthetic-process-value", "synthetic-ci-value", "synthetic-local-value"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is missing", want)
		}
	}
}

func TestTrackerPreviewCIUsesTheSubprojectBlock(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+"subprojects:\n  child: {path: child}\n")
	child := filepath.Join(c.FileDir(), "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(child, "dva.yml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stubTrackerRun(t, failedTrackerRun(child), "", nil)

	write(trackerTestCI)
	withEnvPolicyGlobals(t, c, false)
	if err := previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID); err == nil || !strings.Contains(err.Error(), "tracker not configured") {
		t.Errorf("a child without a block must not inherit the root's: %v", err)
	}

	write("tracker:\n  project_key: child-api\n  provider: github\n  github: {repository: group/child, token_env: DVA_TEST_TRACKER_TOKEN}\n" + trackerTestCI)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if !strings.Contains(out, "project: child-api") || strings.Contains(out, "sample-api") {
		t.Errorf("wrong block:\n%s", out)
	}
}

func TestTrackerPreviewValidate(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+collectErrorsFixture)
	run := func() error { return previewTrackerValidate(trackerPreviewValidateCmd, c) }
	report := trackerPreviewJSON(t, c, run)
	counts := map[string]int{}
	for _, item := range report.Items {
		counts[item.Status]++
		if item.Source != "validate" {
			t.Errorf("source = %q", item.Source)
		}
	}
	if counts["error"] == 0 || counts["warning"] == 0 {
		t.Errorf("counts = %v, want errors and warnings", counts)
	}
	if out := trackerPreviewText(t, c, run); !strings.Contains(out, "source: validate") {
		t.Errorf("text output:\n%s", out)
	}
}

// The preview repeats the check list of dva validate, so a category added there must be added here.
func TestTrackerWarningsMatchValidate(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+collectErrorsFixture)
	body, err := os.ReadFile(c.FilePath())
	if err != nil {
		t.Fatal(err)
	}
	stdout, _, _ := runValidate(t, string(body), true)
	var want validateReport
	if err := json.Unmarshal([]byte(stdout), &want); err != nil {
		t.Fatal(err)
	}
	categories := func(warnings []validateWarning) []string {
		var out []string
		for _, w := range warnings {
			out = append(out, w.Category)
		}
		return out
	}
	if got := categories(trackerValidateWarnings(c)); !slices.Equal(got, categories(want.Warnings)) {
		t.Errorf("warnings = %q, dva validate has %q", got, categories(want.Warnings))
	}
	if got := trackerValidateErrors(c); len(got) != len(want.Errors) {
		t.Errorf("errors = %+v, dva validate has %+v", got, want.Errors)
	}
}

func TestTrackerPreviewDoctor(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+`checks:
  - {name: Sample file exists, type: file_exists, path: absent.txt}
  - {name: Sample command, type: command, command: docker from-command}
  - {name: Sample socket, type: docker_socket}
stack:
  app:
    runners:
      compose: {files: [compose.yml]}
`)
	if err := os.WriteFile(filepath.Join(c.FileDir(), "compose.yml"), []byte("services: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Every skipped check would start this docker.
	bin, marker := t.TempDir(), filepath.Join(t.TempDir(), "started")
	script := "#!/bin/sh\necho \"$@\" >> '" + marker + "'\nexit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/bin"+string(os.PathListSeparator)+"/usr/bin")
	c.Stack["remote"] = &config.LifecycleEntry{Tunnel: &config.TunnelConfig{Hostname: "db.example.com"}}
	run := func() error { return previewTrackerDoctor(trackerPreviewDoctorCmd, c) }
	report := trackerPreviewJSON(t, c, run)
	found := false
	for _, item := range report.Items {
		found = found || item.Subject == "Sample file exists" && item.Status == "failed"
		if slices.Contains([]string{"Sample command", "Sample socket", "Docker daemon accessible", "Compose config resolves"}, item.Subject) {
			t.Errorf("a skipped check was reported: %s", item.Subject)
		}
		if strings.Contains(item.Body, "db.example.com") {
			t.Errorf("a hostname was rendered: %s", item.Body)
		}
	}
	if !found {
		t.Errorf("no item for the failing check: %+v", report.Items)
	}
	if !slices.ContainsFunc(report.Notes, func(n string) bool { return strings.Contains(n, "checks that can use the network are left out") }) {
		t.Errorf("notes = %q", report.Notes)
	}
	if out := trackerPreviewText(t, c, run); !strings.Contains(out, "source: doctor") {
		t.Errorf("text output:\n%s", out)
	}
	if started, err := os.ReadFile(marker); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("docker or a declared command was started: %q, %v", started, err)
	}
	// The same config does start docker in dva doctor, so the marker proves the skip.
	runDoctorChecks(&config.Config{DoctorChecks: c.DoctorChecks[1:2]})
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the docker stand-in does not record its start: %v", err)
	}
}

func TestTrackerPreviewNeedsAValidBlock(t *testing.T) {
	if err := trackerConfigured(&config.Config{}); err == nil || !strings.Contains(err.Error(), "tracker not configured") {
		t.Errorf("err = %v", err)
	}
	if err := trackerConfigured(&config.Config{Tracker: &config.TrackerConfig{ProjectKey: "sample-api"}}); err == nil {
		t.Error("a block without a provider must be refused")
	}
}

func TestCollectTrackerSecrets(t *testing.T) {
	t.Setenv("SAMPLE_API_KEY", "synthetic-process-key")
	c := trackerTestConfig(t, "", trackerTestCI+"vars:\n  APP_NAME: synthetic-plain-name\n  APP_SECRET: synthetic-declared-secret\n")
	profile := c.CI.Profiles["full"]
	profile.Steps[0].Environment = map[string]string{"STEP_TOKEN": "synthetic-step-token"}
	profile.Steps[0].OCI = &config.CIOCI{Environment: map[string]string{"DB_PASSWORD": "synthetic-oci-password"}}
	got := collectTrackerSecrets(c)
	for _, want := range []string{
		trackerTestSecret, "synthetic-process-key", "synthetic-declared-secret", "synthetic-step-token", "synthetic-oci-password",
	} {
		if !slices.Contains(got.values, want) {
			t.Errorf("%s is missing", want)
		}
	}
	if slices.Contains(got.values, "synthetic-plain-name") {
		t.Error("a plain value was taken for a secret")
	}
}

func TestTrackerSecretsCoverStandardChecks(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, `ci:
  contract: standard
  checks:
    unit: {run: "true", environment: {CHECK_TOKEN: synthetic-check-token}}
  dev: {steps: [{uses: unit}]}
  commit: {steps: [{uses: unit}]}
  integrate: {steps: [{uses: unit}]}
  full: {steps: [{name: own, run: "true", environment: {FULL_TOKEN: synthetic-full-token}}]}
`)
	stubTrackerRun(t, failedTrackerRun(c.FileDir()), "a synthetic-check-token b synthetic-full-token\n", nil)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if strings.Contains(out, "synthetic-check-token") || strings.Contains(out, "synthetic-full-token") {
		t.Errorf("a step secret was shown:\n%s", out)
	}
	if !strings.Contains(out, "a [redacted] b [redacted]") {
		t.Errorf("the log line is missing:\n%s", out)
	}
}

func TestTrackerPreviewCIOfAChildMasksTheRootToken(t *testing.T) {
	c := trackerTestConfig(t, trackerTestEvents, trackerTestCI+"subprojects:\n  child: {path: child}\n")
	c.Tracker.GitLab.TokenEnv = "DVA_TEST_ROOT_CRED"
	t.Setenv("DVA_TEST_ROOT_CRED", "synthetic-root-value")
	if isSensitiveEnvName("DVA_TEST_ROOT_CRED") {
		t.Fatal("the test needs a name that the rule does not match")
	}
	child := filepath.Join(c.FileDir(), "child")
	if err := os.Mkdir(child, 0o700); err != nil {
		t.Fatal(err)
	}
	text := "tracker:\n  project_key: child-api\n  provider: github\n  github: {repository: group/child, token_env: DVA_TEST_TRACKER_TOKEN}\n" +
		trackerTestEvents + trackerTestCI
	if err := os.WriteFile(filepath.Join(child, "dva.yml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	stubTrackerRun(t, failedTrackerRun(child), "used synthetic-root-value here\n", nil)
	out := trackerPreviewText(t, c, func() error { return previewTrackerCI(trackerPreviewCICmd, c, trackerTestRunID) })
	if strings.Contains(out, "synthetic-root-value") || !strings.Contains(out, "used [redacted] here") {
		t.Errorf("the root token was not masked:\n%s", out)
	}
}

func TestSensitiveEnvName(t *testing.T) {
	for name, want := range map[string]bool{
		"API_TOKEN": true, "client_secret": true, "PGPASSWORD": true, "DB_PASS": true, "SSH_PASSPHRASE": true,
		"MYSQL_PWD": true, "GITHUB_PAT": true, "PAT": true, "PAT_CI": true, "GCP_CREDENTIALS": true,
		"BASIC_AUTH": true, "SENTRY_DSN": true, "SLACK_WEBHOOK_URL": true, "db.password": true, "SIGNING_KEY": true,
		"PWD": false, "OLDPWD": false, "PATH": false, "MANPATH": false, "GOPATH": false, "PATTERN": false,
		"APP_NAME": false, "": false,
	} {
		if got := isSensitiveEnvName(name); got != want {
			t.Errorf("isSensitiveEnvName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestTrackerSecretsURLUserinfoAndDeclaredNames(t *testing.T) {
	c := trackerTestConfig(t, "  secret_env: [SAMPLE_PIN]\n", `ci:
  profiles:
    full:
      steps:
        - {name: unit, run: "true", environment: {SAMPLE_PIN: synthetic-declared-pin, UPSTREAM: "${SAMPLE_UPSTREAM}"}}
`)
	const (
		escaped = "postgres://app:synthetic%2Dpassword@db.example.com/app"
		raw     = "https://app:synthetic/raw#value@proxy.example.com"
		user    = "https://synthetic-user@git.example.com/x.git"
		plain   = "https://www.example.com/path"
	)
	t.Setenv("SAMPLE_DATABASE", escaped)
	t.Setenv("SAMPLE_UPSTREAM", raw)
	t.Setenv("SAMPLE_REMOTE", user)
	t.Setenv("SAMPLE_SITE", plain)
	got := collectTrackerSecrets(c).values
	for _, want := range []string{
		"synthetic-declared-pin", escaped, "synthetic%2Dpassword", "synthetic-password", raw, "synthetic/raw#value", user,
	} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is missing", want)
		}
	}
	if slices.Contains(got, plain) {
		t.Error("a URL without userinfo was taken for a secret")
	}
}

func TestURLWithOrdinaryParametersIsNotSecret(t *testing.T) {
	secrets := &trackerSecrets{}
	secrets.addVar("SAMPLE_SITE", "https://host/list?author=someone&design=modern&monkey=capuchin&page=2#keyboard")
	secrets.addVar("SAMPLE_SITE", "https://host/list?token=")
	if len(secrets.values) != 0 {
		t.Errorf("values = %q, want none", secrets.values)
	}
}

func TestSensitiveNamesAreTheSameForVariablesAndParameters(t *testing.T) {
	for _, name := range []string{
		"token", "client_secret", "userpass", "db_pwd", "masterkey", "sharedkey", "subscriptionkey", "oauth",
		"credential", "sentry_dsn", "webhook", "jwt", "x-signature", "pat", "github_pat", "sig", "authorization", "monkeytoken",
	} {
		if !isSensitiveEnvName(name) || !isSensitiveParameter(name) {
			t.Errorf("%s: variable = %t, parameter = %t, want both", name, isSensitiveEnvName(name), isSensitiveParameter(name))
		}
	}
	for _, name := range []string{"path", "design", "page", "signal"} {
		if isSensitiveEnvName(name) || isSensitiveParameter(name) {
			t.Errorf("%s was taken for a secret name", name)
		}
	}
	// The differences between the two are deliberate.
	if isSensitiveEnvName("PWD") || !isSensitiveParameter("pwd") {
		t.Error("PWD is a directory as a variable and a password as a parameter")
	}
	for word := range ordinaryWords {
		if !isSensitiveEnvName(word) || isSensitiveParameter(strings.ToLower(word)) || isSensitiveParameter("sort_"+word) {
			t.Errorf("%s must be ordinary only as a parameter", word)
		}
	}
}

// The runner resolves a reference before it joins the arguments for a shell.
func TestTrackerSecretsIncludeTheWordsOfAResolvedArgument(t *testing.T) {
	c := trackerTestConfig(t, "", `interaction:
  probe: {run: "true", default_args: '--token "$SAMPLE" $OPTIONS'}
  quoted: {run: "true", default_args: '--token "$QUOTED" $QUOTED_OPTIONS'}
environment:
  SAMPLE: "synthetic-one synthetic-two"
  OPTIONS: "--api-token synthetic-three"
  QUOTED: 'synthetic"-four five"x'
  QUOTED_OPTIONS: '--api-token=synthetic"-six seven"x'
`)
	got := collectTrackerSecrets(c).values
	for _, want := range []string{
		"synthetic-one", "synthetic-one synthetic-two", "synthetic-three",
		"synthetic-four fivex", `synthetic"-six seven"x`, "synthetic-six sevenx",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("%q is missing", want)
		}
	}
}

func TestTooManyURLParametersMakeTheSecretsIncomplete(t *testing.T) {
	secrets := &trackerSecrets{}
	secrets.addVar("SAMPLE_SITE", "https://host/?"+strings.Repeat("token=a;", 200))
	if secrets.problem != "" {
		t.Errorf("200 parameters are too many: %s", secrets.problem)
	}
	value := "https://host/?" + strings.Repeat("token=a;", 20_000)
	credentials, complete := urlCredentials(value)
	size := 0
	for _, text := range credentials {
		size += len(text)
	}
	if complete || size > 2*maxParameterBytes {
		t.Errorf("complete = %t with %d bytes of readings", complete, size)
	}
	secrets.addVar("SAMPLE_SITE", value)
	if secrets.problem == "" || !slices.Contains(secrets.values, value) {
		t.Errorf("problem = %q, the whole value is secret = %t", secrets.problem, slices.Contains(secrets.values, value))
	}
}

func TestQuoteWithoutAnEndMakesTheSecretsIncomplete(t *testing.T) {
	c := trackerTestConfig(t, "", `interaction:
  probe: {run: "true", default_args: "--api-token 'synthetic-argument"}
`)
	if got := collectTrackerSecrets(c); got.problem == "" || !slices.Contains(got.values, "synthetic-argument") {
		t.Errorf("problem = %q, values hold the argument = %t", got.problem, slices.Contains(got.values, "synthetic-argument"))
	}
}

func TestTrackerSecretsIncludeReplacedLinesAndArguments(t *testing.T) {
	dir := trackerTestConfig(t, "", `env_file: [local.env]
interaction:
  probe: {run: "true", default_args: "--api-token synthetic-argument"}
`).FileDir()
	text := "DVA_TEST_SAMPLE_SECRET=synthetic-first\nDVA_TEST_SAMPLE_SECRET=synthetic-last\n"
	if err := os.WriteFile(filepath.Join(dir, "local.env"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := collectTrackerSecrets(c).values
	for _, want := range []string{"synthetic-first", "synthetic-last", "synthetic-argument"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s is missing", want)
		}
	}
}

func TestURLCredentials(t *testing.T) {
	const token = "synthetic0token"
	for _, tc := range []struct {
		name, value  string
		want, reject []string
	}{
		{"at sign in the query", "https://u:synthetic-pw@host/path?x=a@b", []string{"synthetic-pw"}, []string{"u"}},
		{"at sign in the path", "https://u:synthetic-pw@host/@scope/pkg", []string{"synthetic-pw"}, []string{"u"}},
		{"at sign in the password", "https://u:synthetic@pw@host", []string{"synthetic", "synthetic@pw"}, nil},
		{"scheme in the password", "https://u:synthetic://pw@host", []string{"synthetic://pw"}, nil},
		{
			"comma-separated list", "amqp://a:synthetic-one@h1,amqp://b:synthetic-two@h2,amqp://" + token + "@h3",
			[]string{"synthetic-one", "synthetic-two", token}, []string{"a", "b"},
		},
		{"multi-host list", "kafka://a:synthetic-one@h1,b:synthetic-two@h2/topic", []string{"synthetic-one", "synthetic-two"}, []string{"a", "b"}},
		{"comma in a later password", "kafka://a:synthetic-one@h1,b:synthetic,two@h2", []string{"synthetic-one", "synthetic,two"}, nil},
		{"tokens of a multi-host list", "nats://synthetic0first@h1:4222," + token + "@h2:4222", []string{"synthetic0first", token}, nil},
		{"placeholder on a later host", "nats://h1:4222," + token + ":x-oauth-basic@h2:4222", []string{token}, nil},
		{"list separated by spaces", "http://h0 http://a:synthetic-one@h1 http://b:synthetic-two@h2", []string{"synthetic-one", "synthetic-two"}, nil},
		{"token only", "https://" + token + "@host:8443/path", []string{token}, nil},
		{"token and later at sign", "https://" + token + "@host/path?x=a@b", []string{token}, []string{token + "@host/path?x=a"}},
		{"token with a placeholder", "https://" + token + ":x-oauth-basic@host", []string{token}, nil},
		{"placeholder in another case", "https://" + token + ":X-Access-Token@host/a@b", []string{token}, nil},
		{"token with an empty password", "https://" + token + ":@host", []string{token}, nil},
		{"token after a placeholder", "https://x-access-token:" + token + "@host", []string{token}, []string{"x-access-token"}},
		{"escaped password", "https://u:synthetic%2Dpw@host?x=a@b", []string{"synthetic%2Dpw", "synthetic-pw"}, nil},
		{"escaped token", "https://synthetic%2Dtoken@host", []string{"synthetic%2Dtoken", "synthetic-token"}, nil},
		{"long username", "https://synthetic-user-1:synthetic-pw@host", []string{"synthetic-user-1", "synthetic-pw"}, nil},
		{"ordinary username", "postgres://synthetic-user1:synthetic-pw@db/app", []string{"synthetic-pw"}, []string{"synthetic-user1"}},
		{"query token", "https://host/hook?id=7&token=synthetic%2Dtoken&x=1", []string{"synthetic%2Dtoken", "synthetic-token"}, []string{"7", "1"}},
		{"query compound", "https://host/?api_key=synthetic-one&X-Amz-Signature=synthetic-two", []string{"synthetic-one", "synthetic-two"}, nil},
		{"query with an escaped name", "https://host/?access%5Ftoken=synthetic+token", []string{"synthetic+token", "synthetic token"}, nil},
		{"query second separator", "https://host/?a=1;pwd=synthetic;tail&b=2", []string{"synthetic", "synthetic;tail"}, nil},
		{"query list before a fragment", "https://host/?token=synthetic%2Da,b#frag", []string{"synthetic%2Da", "synthetic%2Da,b", "synthetic-a,b", "synthetic%2Da,b#frag"}, nil},
		{"query with many separators", "https://host/?token=" + strings.Repeat("s,", 40) + "end#frag", []string{strings.Repeat("s,", 40) + "end"}, nil},
		{"fragment token", "https://host/cb#access_token=" + token, []string{token}, nil},
		{"query beside userinfo", "https://u:synthetic-pw@host/?sig=synthetic-sig", []string{"synthetic-pw", "synthetic-sig"}, nil},
		{"registry with a port", "https://registry.example.com:8443/@scope/pkg", nil, []string{"registry.example.com"}},
		{"registry without a port", "https://registry.example.com/@scope/pkg", nil, []string{"registry.example.com/"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			secrets := &trackerSecrets{}
			secrets.addVar("SAMPLE_SITE", tc.value)
			for _, want := range append(tc.want, tc.value) {
				if !slices.Contains(secrets.values, want) {
					t.Errorf("%q is missing from %q", want, secrets.values)
				}
			}
			for _, reject := range tc.reject {
				if slices.Contains(secrets.values, reject) {
					t.Errorf("%q was taken for a secret", reject)
				}
			}
		})
	}
	for _, value := range []string{"https://host/path", "user@example.com", "git@host:group/repo.git", ""} {
		if got, complete := urlCredentials(value); len(got) != 0 || !complete {
			t.Errorf("urlCredentials(%q) = %q", value, got)
		}
	}
}
