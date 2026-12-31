package cli

import (
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// trackerSecrets collects the values that must not leave the host. problem says why the list is
// incomplete. It never holds a value.
type trackerSecrets struct {
	names   map[string]bool // declared secret by a tracker block
	values  []string
	problem string
}

// docs/76-issue-tracker-fields.md owns this list. PASS covers PASSWORD and PASSPHRASE. PAT
// counts only as a whole word, so PATH is not a match.
var sensitiveEnvName = regexp.MustCompile(
	`TOKEN|SECRET|PASS|PWD|KEY|CREDENTIAL|AUTH|DSN|WEBHOOK|(^|[^A-Z0-9])PAT([^A-Z0-9]|$)`)

// urlUserinfo matches up to the last @, because a password can hold an unescaped /, ? or #.
// It takes some URLs without userinfo too, such as one with @ in its path.
var urlUserinfo = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://([^\s]*)@`)

func isSensitiveEnvName(name string) bool {
	name = strings.ToUpper(name)
	return name != "PWD" && name != "OLDPWD" && sensitiveEnvName.MatchString(name)
}

func (s *trackerSecrets) add(values ...string) {
	for _, value := range values {
		if value != "" {
			s.values = append(s.values, value)
		}
	}
}

func (s *trackerSecrets) addVar(name, value string) {
	if s.names[name] || isSensitiveEnvName(name) {
		s.add(value)
	}
	for _, match := range urlUserinfo.FindAllStringSubmatch(value, -1) {
		s.add(value)
		// A tool can print the password without the URL around it, escaped or not.
		if _, password, found := strings.Cut(match[1], ":"); found {
			s.add(password)
			if plain, err := url.PathUnescape(password); err == nil && plain != password {
				s.add(plain)
			}
		}
	}
}

// addConfig adds what c itself passes to a child: its env inputs and every variable it declares.
func (s *trackerSecrets) addConfig(c *config.Config) {
	load := newOwnedConfigEnvironment(c)
	for name, value := range load.env.Vars {
		s.addVar(name, value)
	}
	c.VisitDeclaredEnvironment(func(name, value string) {
		s.addVar(name, value)
		if resolved := load.env.Interpolate(value); resolved != value {
			s.addVar(name, resolved)
		}
	})
	s.add(c.SopsEnvValues(load.report, load.env)...)
	if load.report.Incomplete() || len(c.UnsealedEnvTargets(load.report)) > 0 {
		s.problem = "an environment input could not be read"
	}
}

func collectTrackerSecrets(configs ...*config.Config) *trackerSecrets {
	s := &trackerSecrets{names: map[string]bool{}}
	// All names first: one config can declare a name whose value only another one sets.
	for _, c := range configs {
		for _, name := range c.Tracker.SecretEnvNames() {
			s.names[name] = true
		}
	}
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		s.addVar(name, value)
	}
	for _, c := range configs {
		s.addConfig(c)
	}
	slices.Sort(s.values)
	s.values = slices.Compact(s.values)
	return s
}
