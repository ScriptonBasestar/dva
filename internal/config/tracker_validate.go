package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	maxTrackerItems    = 50
	maxTrackerLogLines = 200
	minTrackerTimeout  = time.Second
	maxTrackerTimeout  = 60 * time.Second
)

var trackerPlaceholders = []string{"{fingerprint}", "{label}", "{id}", "{project_key}"}

var (
	trackerProjectKeyPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	trackerLabelPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,49}$`)
	trackerEnvNamePattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	trackerRepositoryPattern  = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	trackerGitLabPathPattern  = regexp.MustCompile(`^[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*$`)
	trackerJiraProjectPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)
	trackerPlaceholderPattern = regexp.MustCompile(`\{[A-Za-z_][A-Za-z0-9_-]*\}`)
)

// ValidateTracker checks the merged tracker block. It reads no network and no environment
// values, and its messages name fields without repeating the rejected value.
func (c *Config) ValidateTracker() []error {
	t := c.Tracker
	if t == nil {
		return nil
	}
	v := &trackerValidation{}
	for _, problem := range t.problems {
		v.errs = append(v.errs, errors.New(problem))
	}
	v.required("tracker.project_key", t.ProjectKey, trackerProjectKeyPattern)
	v.provider(t)
	v.labels("tracker.labels", t.Labels)
	v.envNames("tracker.secret_env", t.SecretEnv)
	v.enum("tracker.dedupe.on_open", t.OnOpenPolicy(), TrackerOnOpenComment, TrackerOnOpenSilent)
	v.enum("tracker.dedupe.on_closed", t.OnClosedPolicy(), TrackerOnClosedNew, TrackerOnClosedReopen)
	v.dedupeOperations(t)
	v.intRange("tracker.limits.max_items_per_run", t.MaxItemsPerRun(), 1, maxTrackerItems)
	v.ciFailure(t.CIFailureEvent(), c.CI)
	return v.errs
}

type trackerValidation struct{ errs []error }

func (v *trackerValidation) add(field, format string, args ...any) {
	v.errs = append(v.errs, fmt.Errorf("%s: %s", field, fmt.Sprintf(format, args...)))
}

// required reports a missing value, or one that does not match pattern.
func (v *trackerValidation) required(field, value string, pattern *regexp.Regexp) {
	switch {
	case value == "":
		v.add(field, "is required")
	case !pattern.MatchString(value):
		v.add(field, "must match %s", pattern)
	}
}

func (v *trackerValidation) enum(field, value string, allowed ...string) {
	if !slices.Contains(allowed, value) {
		v.add(field, "must be one of: %s", strings.Join(allowed, ", "))
	}
}

func (v *trackerValidation) intRange(field string, value, low, high int) {
	if value < low || value > high {
		v.add(field, "must be between %d and %d", low, high)
	}
}

func (v *trackerValidation) labels(field string, labels []string) {
	for i, label := range labels {
		if !trackerLabelPattern.MatchString(label) {
			v.add(fmt.Sprintf("%s.%d", field, i), "must be 1 to 50 characters matching ^[A-Za-z0-9][A-Za-z0-9._:-]*$")
		}
	}
}

func (v *trackerValidation) envNames(field string, names []string) {
	for i, name := range names {
		if !trackerEnvNamePattern.MatchString(name) {
			v.add(fmt.Sprintf("%s.%d", field, i), "must be an environment variable name matching %s", trackerEnvNamePattern)
		}
	}
}

func (v *trackerValidation) timeout(field, value string) {
	if value == "" {
		return
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < minTrackerTimeout || d > maxTrackerTimeout {
		v.add(field, "must be a duration between 1s and 60s")
	}
}

// singleLine reports a free-text name that is blank or holds control characters.
func (v *trackerValidation) singleLine(field, value string) {
	if strings.TrimSpace(value) == "" {
		v.add(field, "is required")
	} else if strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		v.add(field, "must be a single line")
	}
}

func (v *trackerValidation) provider(t *TrackerConfig) {
	if t.Provider == "" {
		v.add("tracker.provider", "is required")
		return
	}
	if !slices.Contains(trackerProviders, t.Provider) {
		v.enum("tracker.provider", t.Provider, trackerProviders...)
		return
	}
	declared := map[string]bool{
		TrackerProviderGitHub:  t.GitHub != nil,
		TrackerProviderGitLab:  t.GitLab != nil,
		TrackerProviderJira:    t.Jira != nil,
		TrackerProviderCommand: t.Command != nil,
	}
	for _, name := range trackerProviders {
		if name != t.Provider && declared[name] {
			v.add("tracker."+name, "is not allowed with provider %s", t.Provider)
		}
	}
	if !declared[t.Provider] {
		v.add("tracker."+t.Provider, "is required with provider %s", t.Provider)
		return
	}
	switch t.Provider {
	case TrackerProviderGitHub:
		p := t.GitHub
		v.required("tracker.github.repository", p.Repository, trackerRepositoryPattern)
		v.required("tracker.github.token_env", p.TokenEnv, trackerEnvNamePattern)
		if p.BaseURL != "" {
			v.baseURL("tracker.github.base_url", p.BaseURL, p.InsecureHTTP)
		}
		v.timeout("tracker.github.timeout", p.Timeout)
	case TrackerProviderGitLab:
		p := t.GitLab
		v.baseURL("tracker.gitlab.base_url", p.BaseURL, p.InsecureHTTP)
		v.required("tracker.gitlab.project", p.Project, trackerGitLabPathPattern)
		v.required("tracker.gitlab.token_env", p.TokenEnv, trackerEnvNamePattern)
		v.timeout("tracker.gitlab.timeout", p.Timeout)
	case TrackerProviderJira:
		v.jira(t.Jira)
	case TrackerProviderCommand:
		v.command(t.Command)
	}
}

func (v *trackerValidation) jira(p *TrackerJiraConfig) {
	v.baseURL("tracker.jira.base_url", p.BaseURL, p.InsecureHTTP)
	v.required("tracker.jira.project", p.Project, trackerJiraProjectPattern)
	v.singleLine("tracker.jira.issue_type", p.IssueType)
	v.required("tracker.jira.token_env", p.TokenEnv, trackerEnvNamePattern)
	if p.ReopenTransition != "" {
		v.singleLine("tracker.jira.reopen_transition", p.ReopenTransition)
	}
	v.timeout("tracker.jira.timeout", p.Timeout)
	switch p.Deployment {
	case "":
		v.add("tracker.jira.deployment", "is required")
	case TrackerJiraCloud:
		v.required("tracker.jira.email_env", p.EmailEnv, trackerEnvNamePattern)
	case TrackerJiraDataCenter:
		if p.EmailEnv != "" {
			v.add("tracker.jira.email_env", "is allowed only with deployment cloud")
		}
	default:
		v.enum("tracker.jira.deployment", p.Deployment, TrackerJiraCloud, TrackerJiraDataCenter)
	}
}

func (v *trackerValidation) command(p *TrackerCommandConfig) {
	v.argv("tracker.command.check", p.Check, true, false)
	v.argv("tracker.command.find", p.Find, true, false)
	v.argv("tracker.command.create", p.Create, true, false)
	v.argv("tracker.command.comment", p.Comment, false, true)
	v.argv("tracker.command.reopen", p.Reopen, false, true)
	v.argv("tracker.command.status", p.Status, false, true)
	v.envNames("tracker.command.env", p.Env)
	v.envNames("tracker.command.secret_env", p.SecretEnv)
	v.timeout("tracker.command.timeout", p.Timeout)
}

// argv checks one command. hasID says that the operation is about an existing item.
func (v *trackerValidation) argv(field string, argv []string, required, hasID bool) {
	if len(argv) == 0 {
		if required {
			v.add(field, "is required")
		}
		return
	}
	if strings.TrimSpace(argv[0]) == "" {
		v.add(field+".0", "must name a program")
	}
	if slices.ContainsFunc(trackerPlaceholders, func(p string) bool { return strings.Contains(argv[0], p) }) {
		// An id comes from the tracker: it must not choose the program.
		v.add(field+".0", "must not hold a placeholder")
	}
	if !hasID && slices.ContainsFunc(argv, func(arg string) bool { return strings.Contains(arg, "{id}") }) {
		v.add(field, "has no {id}: only comment, reopen and status are about an existing item")
	}
	for i, arg := range argv {
		for _, placeholder := range trackerPlaceholderPattern.FindAllString(arg, -1) {
			if !slices.Contains(trackerPlaceholders, placeholder) {
				v.add(fmt.Sprintf("%s.%d", field, i), "has an unknown placeholder; allowed: %s", strings.Join(trackerPlaceholders, ", "))
				break
			}
		}
	}
}

// baseURL requires https, or http to a loopback host or with insecure_http. The parse error
// is not shown because it quotes the URL, which may hold credentials.
func (v *trackerValidation) baseURL(field, value string, insecure *bool) {
	if value == "" {
		v.add(field, "is required")
		return
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		v.add(field, "must be an absolute https URL")
		return
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		v.add(field, "must not contain credentials, a query or a fragment")
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) && (insecure == nil || !*insecure) {
		v.add(field, "must use https; plain http outside loopback needs insecure_http: true")
	}
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// dedupeOperations requires the operations the dedupe policy would call.
func (v *trackerValidation) dedupeOperations(t *TrackerConfig) {
	reopen := t.OnClosedPolicy() == TrackerOnClosedReopen
	if p := t.Command; p != nil && t.Provider == TrackerProviderCommand {
		if reopen && len(p.Reopen) == 0 {
			v.add("tracker.dedupe.on_closed", "reopen needs tracker.command.reopen")
		}
		if (reopen || t.OnOpenPolicy() == TrackerOnOpenComment) && len(p.Comment) == 0 {
			v.add("tracker.dedupe", "on_open: comment (the default) and on_closed: reopen need tracker.command.comment")
		}
	}
	if p := t.Jira; p != nil && t.Provider == TrackerProviderJira && reopen && p.ReopenTransition == "" {
		v.add("tracker.dedupe.on_closed", "reopen needs tracker.jira.reopen_transition")
	}
}

func (v *trackerValidation) ciFailure(event TrackerCIFailureEvent, ci *CIConfig) {
	const field = "tracker.events.ci_failure"
	v.labels(field+".labels", event.Labels)
	v.intRange(field+".log_excerpt.max_lines", event.MaxLogLines(), 0, maxTrackerLogLines)
	if event.Enabled == nil || !*event.Enabled {
		return
	}
	if len(event.Profiles) == 0 {
		v.add(field+".profiles", "is required when the event is enabled")
	}
	for i, name := range event.Profiles {
		declared := false
		if ci != nil {
			_, declared = ci.profile(name)
		}
		if !declared {
			v.add(fmt.Sprintf("%s.profiles.%d", field, i), "names a profile that the ci section does not declare")
		}
	}
}
