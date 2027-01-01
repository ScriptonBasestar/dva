package config

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Tracker provider names, and the policies and Jira deployments they accept.
const (
	TrackerProviderGitHub  = "github"
	TrackerProviderGitLab  = "gitlab"
	TrackerProviderJira    = "jira"
	TrackerProviderCommand = "command"

	TrackerOnOpenComment  = "comment"
	TrackerOnOpenSilent   = "silent"
	TrackerOnClosedNew    = "new"
	TrackerOnClosedReopen = "reopen"

	TrackerJiraCloud      = "cloud"
	TrackerJiraDataCenter = "data_center"

	// DefaultTrackerMaxItems is limits.max_items_per_run when it is not declared.
	DefaultTrackerMaxItems = 5
)

var trackerProviders = []string{
	TrackerProviderGitHub, TrackerProviderGitLab, TrackerProviderJira, TrackerProviderCommand,
}

// TrackerConfig declares how failures are reported to an issue tracker (docs/76). Optional
// booleans and integers are pointers so an override can set false or 0 over a base value.
type TrackerConfig struct {
	ProjectKey string                `yaml:"project_key,omitempty" json:"project_key,omitempty"`
	Provider   string                `yaml:"provider,omitempty" json:"provider,omitempty"`
	GitHub     *TrackerGitHubConfig  `yaml:"github,omitempty" json:"github,omitempty"`
	GitLab     *TrackerGitLabConfig  `yaml:"gitlab,omitempty" json:"gitlab,omitempty"`
	Jira       *TrackerJiraConfig    `yaml:"jira,omitempty" json:"jira,omitempty"`
	Command    *TrackerCommandConfig `yaml:"command,omitempty" json:"command,omitempty"`
	Labels     []string              `yaml:"labels,omitempty" json:"labels,omitempty"`
	Dedupe     *TrackerDedupeConfig  `yaml:"dedupe,omitempty" json:"dedupe,omitempty"`
	Limits     *TrackerLimitsConfig  `yaml:"limits,omitempty" json:"limits,omitempty"`
	Events     *TrackerEventsConfig  `yaml:"events,omitempty" json:"events,omitempty"`
	// SecretEnv names further variables to redact, for every provider. They are not passed on.
	SecretEnv []string `yaml:"secret_env,omitempty" json:"secret_env,omitempty"`

	// problems are the shape errors found while decoding: unknown keys and values of the
	// wrong type. The JSON schema sees only the root file, so modules and the override
	// rely on these. They name fields, never values.
	problems []string
	// layerSecrets keeps the secret names of every merged layer: a later layer that replaces a
	// list or a token variable must not make an earlier value printable.
	layerSecrets []string
}

// TrackerGitHubConfig is the tracker.github block.
type TrackerGitHubConfig struct {
	Repository   string `yaml:"repository,omitempty" json:"repository,omitempty"`
	TokenEnv     string `yaml:"token_env,omitempty" json:"token_env,omitempty"`
	BaseURL      string `yaml:"base_url,omitempty" json:"base_url,omitempty"`
	CAFile       string `yaml:"ca_file,omitempty" json:"ca_file,omitempty"`
	InsecureHTTP *bool  `yaml:"insecure_http,omitempty" json:"insecure_http,omitempty"`
	Timeout      string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// TrackerGitLabConfig is the tracker.gitlab block. Project is a path or a numeric id.
type TrackerGitLabConfig struct {
	BaseURL      string `yaml:"base_url,omitempty" json:"base_url,omitempty"`
	Project      string `yaml:"project,omitempty" json:"project,omitempty" tracker:"number"`
	TokenEnv     string `yaml:"token_env,omitempty" json:"token_env,omitempty"`
	CAFile       string `yaml:"ca_file,omitempty" json:"ca_file,omitempty"`
	InsecureHTTP *bool  `yaml:"insecure_http,omitempty" json:"insecure_http,omitempty"`
	Timeout      string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// TrackerJiraConfig is the tracker.jira block.
type TrackerJiraConfig struct {
	BaseURL          string `yaml:"base_url,omitempty" json:"base_url,omitempty"`
	Deployment       string `yaml:"deployment,omitempty" json:"deployment,omitempty"`
	Project          string `yaml:"project,omitempty" json:"project,omitempty"`
	IssueType        string `yaml:"issue_type,omitempty" json:"issue_type,omitempty"`
	TokenEnv         string `yaml:"token_env,omitempty" json:"token_env,omitempty"`
	EmailEnv         string `yaml:"email_env,omitempty" json:"email_env,omitempty"`
	ReopenTransition string `yaml:"reopen_transition,omitempty" json:"reopen_transition,omitempty"`
	CAFile           string `yaml:"ca_file,omitempty" json:"ca_file,omitempty"`
	InsecureHTTP     *bool  `yaml:"insecure_http,omitempty" json:"insecure_http,omitempty"`
	Timeout          string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

// TrackerCommandConfig is the tracker.command block: one argv per operation, run without a shell.
type TrackerCommandConfig struct {
	Env       []string `yaml:"env,omitempty" json:"env,omitempty"`
	SecretEnv []string `yaml:"secret_env,omitempty" json:"secret_env,omitempty"`
	Timeout   string   `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	Check     []string `yaml:"check,omitempty" json:"check,omitempty"`
	Find      []string `yaml:"find,omitempty" json:"find,omitempty"`
	Create    []string `yaml:"create,omitempty" json:"create,omitempty"`
	Comment   []string `yaml:"comment,omitempty" json:"comment,omitempty"`
	Reopen    []string `yaml:"reopen,omitempty" json:"reopen,omitempty"`
	Status    []string `yaml:"status,omitempty" json:"status,omitempty"`
}

// TrackerDedupeConfig selects what happens when the same problem is already tracked.
type TrackerDedupeConfig struct {
	OnOpen   string `yaml:"on_open,omitempty" json:"on_open,omitempty"`
	OnClosed string `yaml:"on_closed,omitempty" json:"on_closed,omitempty"`
}

// TrackerLimitsConfig bounds one reporting run.
type TrackerLimitsConfig struct {
	MaxItemsPerRun *int `yaml:"max_items_per_run,omitempty" json:"max_items_per_run,omitempty"`
}

// TrackerEventsConfig enables the result sources that may be reported.
type TrackerEventsConfig struct {
	CIFailure *TrackerCIFailureEvent `yaml:"ci_failure,omitempty" json:"ci_failure,omitempty"`
	Validate  *TrackerValidateEvent  `yaml:"validate,omitempty" json:"validate,omitempty"`
	Doctor    *TrackerDoctorEvent    `yaml:"doctor,omitempty" json:"doctor,omitempty"`
}

// TrackerCIFailureEvent configures reports of failed CI steps.
type TrackerCIFailureEvent struct {
	Enabled        *bool              `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Profiles       []string           `yaml:"profiles,omitempty" json:"profiles,omitempty"`
	Labels         []string           `yaml:"labels,omitempty" json:"labels,omitempty"`
	IncludeMessage *bool              `yaml:"include_message,omitempty" json:"include_message,omitempty"`
	LogExcerpt     *TrackerLogExcerpt `yaml:"log_excerpt,omitempty" json:"log_excerpt,omitempty"`
}

// TrackerLogExcerpt bounds the run log tail added to a CI report. 0 lines adds none.
type TrackerLogExcerpt struct {
	MaxLines *int `yaml:"max_lines,omitempty" json:"max_lines,omitempty"`
}

// TrackerValidateEvent configures reports of dva validate problems.
type TrackerValidateEvent struct {
	Enabled         *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	IncludeWarnings *bool `yaml:"include_warnings,omitempty" json:"include_warnings,omitempty"`
	IncludeMessage  *bool `yaml:"include_message,omitempty" json:"include_message,omitempty"`
}

// TrackerDoctorEvent configures reports of failed dva doctor checks.
type TrackerDoctorEvent struct {
	Enabled        *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	IncludeMessage *bool `yaml:"include_message,omitempty" json:"include_message,omitempty"`
}

// CIFailureEvent returns events.ci_failure, or its zero value (everything off).
func (t *TrackerConfig) CIFailureEvent() TrackerCIFailureEvent {
	if t == nil || t.Events == nil || t.Events.CIFailure == nil {
		return TrackerCIFailureEvent{}
	}
	return *t.Events.CIFailure
}

// ValidateEvent returns events.validate, or its zero value (everything off).
func (t *TrackerConfig) ValidateEvent() TrackerValidateEvent {
	if t == nil || t.Events == nil || t.Events.Validate == nil {
		return TrackerValidateEvent{}
	}
	return *t.Events.Validate
}

// DoctorEvent returns events.doctor, or its zero value (everything off).
func (t *TrackerConfig) DoctorEvent() TrackerDoctorEvent {
	if t == nil || t.Events == nil || t.Events.Doctor == nil {
		return TrackerDoctorEvent{}
	}
	return *t.Events.Doctor
}

// MaxLogLines returns log_excerpt.max_lines, 0 when it is not declared.
func (e TrackerCIFailureEvent) MaxLogLines() int {
	if e.LogExcerpt == nil || e.LogExcerpt.MaxLines == nil {
		return 0
	}
	return *e.LogExcerpt.MaxLines
}

// MaxItemsPerRun returns limits.max_items_per_run or its default.
func (t *TrackerConfig) MaxItemsPerRun() int {
	if t == nil || t.Limits == nil || t.Limits.MaxItemsPerRun == nil {
		return DefaultTrackerMaxItems
	}
	return *t.Limits.MaxItemsPerRun
}

// OperationTimeout returns the timeout of the selected provider, 0 when it is not declared. The
// block must have passed ValidateTracker.
func (t *TrackerConfig) OperationTimeout() time.Duration {
	value := ""
	switch {
	case t.Provider == TrackerProviderGitHub && t.GitHub != nil:
		value = t.GitHub.Timeout
	case t.Provider == TrackerProviderGitLab && t.GitLab != nil:
		value = t.GitLab.Timeout
	case t.Provider == TrackerProviderJira && t.Jira != nil:
		value = t.Jira.Timeout
	case t.Provider == TrackerProviderCommand && t.Command != nil:
		value = t.Command.Timeout
	}
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0
	}
	return d
}

// OnOpenPolicy returns dedupe.on_open or its default.
func (t *TrackerConfig) OnOpenPolicy() string {
	if t == nil || t.Dedupe == nil || t.Dedupe.OnOpen == "" {
		return TrackerOnOpenComment
	}
	return t.Dedupe.OnOpen
}

// OnClosedPolicy returns dedupe.on_closed or its default.
func (t *TrackerConfig) OnClosedPolicy() string {
	if t == nil || t.Dedupe == nil || t.Dedupe.OnClosed == "" {
		return TrackerOnClosedNew
	}
	return t.Dedupe.OnClosed
}

// SecretEnvNames returns the variable names whose values are secret: the token variable of
// every declared provider block, the Jira account email, command.secret_env and
// tracker.secret_env, in any merged layer.
func (t *TrackerConfig) SecretEnvNames() []string {
	if t == nil {
		return nil
	}
	names := slices.Concat(t.layerSecrets, t.SecretEnv)
	add := func(name string) {
		if name != "" {
			names = append(names, name)
		}
	}
	if t.GitHub != nil {
		add(t.GitHub.TokenEnv)
	}
	if t.GitLab != nil {
		add(t.GitLab.TokenEnv)
	}
	if t.Jira != nil {
		add(t.Jira.TokenEnv)
		add(t.Jira.EmailEnv)
	}
	if t.Command != nil {
		names = append(names, t.Command.SecretEnv...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// UnmarshalYAML decodes the block and records unknown keys and wrong types instead of
// failing the load: a command that does not use the tracker must keep working, and yaml's
// own type errors quote the value, which may be a pasted token.
func (t *TrackerConfig) UnmarshalYAML(node *yaml.Node) error {
	unreadable := fmt.Errorf("tracker: not a readable YAML mapping (line %d)", node.Line)
	var raw any
	if err := node.Decode(&raw); err != nil {
		return unreadable
	}
	var problems []string
	clean, _ := cleanTrackerValue("tracker", raw, reflect.TypeFor[TrackerConfig](), false, &problems)
	data, err := yaml.Marshal(clean)
	if err != nil {
		return unreadable
	}
	type plain TrackerConfig
	var decoded plain
	if err := yaml.Unmarshal(data, &decoded); err != nil {
		return unreadable
	}
	*t = TrackerConfig(decoded)
	t.problems = problems
	return nil
}

// cleanTrackerValue returns value restricted to what typ can hold, recording each part it
// drops. The struct tags are the single list of known keys.
func cleanTrackerValue(path string, value any, typ reflect.Type, number bool, problems *[]string) (any, bool) {
	if value == nil {
		return nil, false
	}
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	reject := func(want string) (any, bool) {
		*problems = append(*problems, fmt.Sprintf("%s: must be %s", path, want))
		return nil, false
	}
	switch typ.Kind() {
	case reflect.Struct:
		return cleanTrackerSection(path, value, typ, problems)
	case reflect.Slice:
		items, ok := value.([]any)
		if !ok {
			return reject("a list of strings")
		}
		out := make([]any, 0, len(items))
		for i, item := range items {
			text, ok := item.(string)
			if !ok {
				*problems = append(*problems, fmt.Sprintf("%s.%d: must be a string", path, i))
				continue
			}
			out = append(out, text)
		}
		return out, true
	case reflect.Bool:
		if v, ok := value.(bool); ok {
			return v, true
		}
		return reject("a YAML boolean (true or false without quotes)")
	case reflect.Int:
		if v, ok := value.(int); ok {
			return v, true
		}
		return reject("an integer")
	default:
		if v, ok := value.(string); ok {
			return v, true
		}
		if v, ok := value.(int); ok && number {
			return fmt.Sprint(v), true
		}
		return reject("a string")
	}
}

func cleanTrackerSection(path string, value any, typ reflect.Type, problems *[]string) (any, bool) {
	section, ok := value.(map[string]any)
	if !ok {
		*problems = append(*problems, path+": must be a mapping")
		return nil, false
	}
	out := make(map[string]any, len(section))
	known := make(map[string]bool, typ.NumField())
	for field := range typ.Fields() {
		if !field.IsExported() {
			continue
		}
		key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		known[key] = true
		number := field.Tag.Get("tracker") == "number"
		if v, ok := cleanTrackerValue(path+"."+key, section[key], field.Type, number, problems); ok {
			out[key] = v
		}
	}
	unnamed := 0
	for _, key := range slices.Sorted(maps.Keys(section)) {
		if known[key] {
			continue
		}
		// A key of another shape may be a misplaced value, so only short identifiers are named.
		if len(key) <= 32 && trackerEnvNamePattern.MatchString(key) {
			*problems = append(*problems, fmt.Sprintf("%s.%s: unknown field", path, key))
		} else {
			unnamed++
		}
	}
	if unnamed > 0 {
		*problems = append(*problems, fmt.Sprintf("%s: %d unknown field(s)", path, unnamed))
	}
	return out, true
}

// mergeTrackerConfig deep-merges other into base. provider is structural, like plugin and
// runner, so changing it is an error.
func mergeTrackerConfig(base, other *TrackerConfig) (*TrackerConfig, error) {
	if base == nil {
		return other, nil
	}
	if base.Provider != "" && other.Provider != "" && base.Provider != other.Provider {
		if slices.Contains(trackerProviders, base.Provider) && slices.Contains(trackerProviders, other.Provider) {
			return nil, fmt.Errorf("cannot override tracker.provider: %q → %q (restricted field)", base.Provider, other.Provider)
		}
		return nil, fmt.Errorf("cannot override tracker.provider (restricted field)")
	}
	merged := *base
	mergeTrackerFields(reflect.ValueOf(&merged).Elem(), reflect.ValueOf(other).Elem())
	merged.problems = append(slices.Clone(base.problems), other.problems...)
	merged.layerSecrets = slices.Concat(base.SecretEnvNames(), other.SecretEnvNames())
	return &merged, nil
}

// mergeTrackerFields copies every declared field of other over base: sections merge key by
// key, while scalars and lists replace. Sections are copied so neither input changes.
func mergeTrackerFields(base, other reflect.Value) {
	for i := range base.NumField() {
		if !base.Type().Field(i).IsExported() {
			continue
		}
		dst, src := base.Field(i), other.Field(i)
		if src.IsZero() {
			continue
		}
		if src.Kind() == reflect.Pointer && src.Elem().Kind() == reflect.Struct && !dst.IsNil() {
			section := reflect.New(src.Type().Elem())
			section.Elem().Set(dst.Elem())
			mergeTrackerFields(section.Elem(), src.Elem())
			dst.Set(section)
			continue
		}
		dst.Set(src)
	}
}
