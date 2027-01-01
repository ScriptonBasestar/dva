package cli

import (
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// trackerSecrets collects the values that must not leave the host. problem says why the list is
// incomplete. It never holds a value.
type trackerSecrets struct {
	names   map[string]bool // declared secret by a tracker block
	values  []string
	problem string
	// declared holds every value that a config gives to a variable, and references the names that
	// a registered value refers to. See addReferenced.
	declared   map[string][]string
	references []string
	// resolved says for each argument location whether some scope that runs it resolves its
	// secrets. See addScopes.
	resolved map[any]bool
}

const (
	problemArguments = "the arguments of a command have a quote without an end, or are too long or too deeply nested"
	problemReference = "a secret argument refers to a variable without a value, or to one that only a shell knows"
)

// sensitiveName matches the upper-case name of a variable or of a URL parameter that holds a
// credential. docs/76-issue-tracker-fields.md owns this list. PASS covers PASSWORD and
// PASSPHRASE. PAT and SIG count only as a whole word, so PATH and DESIGN are no match.
var sensitiveName = regexp.MustCompile(
	`TOKEN|SECRET|PASS|PWD|KEY|CREDENTIAL|AUTH|DSN|WEBHOOK|JWT|SIGNATURE|(^|[^A-Z0-9])(PAT|SIG)([^A-Z0-9]|$)`)

var nameWord = regexp.MustCompile(`[A-Z]+`)

// ordinaryWords hold a word of sensitiveName by chance. They are common in the query of a URL
// and count there only as a whole word: monkey is ordinary, monkeytoken is not.
var ordinaryWords = map[string]bool{
	"AUTHOR": true, "AUTHORS": true, "COMPASS": true, "DONKEY": true, "HOCKEY": true,
	"KEYBOARD": true, "KEYBOARDS": true, "KEYNOTE": true, "KEYWORD": true, "KEYWORDS": true,
	"MONKEY": true, "MONKEYS": true, "PASSAGE": true, "PASSENGER": true, "PASSENGERS": true,
	"TURKEY": true,
}

var (
	urlScheme = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://`)
	// urlPort is what follows the first colon when it is host:port and not user:password.
	urlPort = regexp.MustCompile(`^[0-9]+[/?#]`)
)

// minTokenUsername is the length from which a URL username beside a real password is taken for
// a token. Shorter ones, such as postgres, are ordinary text that must stay readable.
const minTokenUsername = 16

// placeholderPasswords are the fixed words that services accept when the username is the token.
var placeholderPasswords = map[string]bool{
	"": true, "x": true, "x-oauth-basic": true, "x-access-token": true, "x-oauth-token": true,
	"x-token-auth": true, "oauth2": true, "oauth2accesstoken": true, "api_token": true,
}

func isSensitiveEnvName(name string) bool {
	name = strings.ToUpper(name)
	return name != "PWD" && name != "OLDPWD" && sensitiveName.MatchString(name)
}

// isSensitiveParameter reports whether a URL parameter holds a credential. It uses the rule for
// variables, except that pwd is a password here and that ordinaryWords are left out.
func isSensitiveParameter(name string) bool {
	return sensitiveName.MatchString(nameWord.ReplaceAllStringFunc(strings.ToUpper(name), func(word string) string {
		if ordinaryWords[word] {
			return ""
		}
		return word
	}))
}

func (s *trackerSecrets) add(values ...string) {
	for _, value := range values {
		if value != "" {
			s.values = append(s.values, value)
		}
	}
}

// addVar reports whether value was registered.
func (s *trackerSecrets) addVar(name, value string) bool {
	secret := s.names[name] || isSensitiveEnvName(name)
	if secret {
		s.add(value)
	}
	credentials, complete := urlCredentials(value)
	if len(credentials) > 0 {
		s.add(value)
		s.add(credentials...)
	}
	if !complete {
		s.problem = "a URL has too many secret parameters to read"
	}
	return secret || len(credentials) > 0
}

// urlCredentials returns what a tool could print on its own from the userinfo and the secret
// parameters of each URL in value, raw and percent-decoded. Parsers disagree on which @ ends the
// userinfo, and a password can hold an unescaped @, /, ? or #, so every reading is returned. A
// URL with an @ that gives no credential returns an empty string, which still marks value as
// secret. complete is false when the parameters went past maxParameterBytes.
func urlCredentials(value string) (out []string, complete bool) {
	budget := maxParameterBytes
	add := func(text string) {
		out = append(out, text)
		if plain := percentDecoded(text); plain != text {
			out = append(out, plain)
		}
	}
	// addUserinfo reads rest, which starts with a userinfo, once for each @ in ends.
	addUserinfo := func(rest string, ends []int) {
		colon := strings.Index(rest, ":")
		username, tokenUsername := "", false
		if colon >= 0 {
			username = rest[:colon]
			tokenUsername = len(username) >= minTokenUsername && !urlPort.MatchString(rest[colon+1:])
		}
		for _, end := range ends {
			if colon < 0 || end < colon {
				// No password. A slash before the @ means that it belongs to the path.
				if name := rest[:end]; !strings.ContainsAny(name, "/?#") {
					add(name)
				}
				continue
			}
			password := rest[colon+1 : end]
			add(password)
			tokenUsername = tokenUsername || placeholderPasswords[strings.ToLower(percentDecoded(password))]
		}
		if tokenUsername && !strings.ContainsAny(username, "/?#") {
			add(username)
		}
	}
	schemes := urlScheme.FindAllStringIndex(value, -1)
	for i, scheme := range schemes {
		rest := value[scheme[1]:]
		if end := strings.IndexFunc(rest, unicode.IsSpace); end >= 0 {
			rest = rest[:end]
		}
		for _, secret := range urlParameterSecrets(rest, &budget) {
			add(secret)
		}
		last := strings.LastIndex(rest, "@")
		if last < 0 {
			continue
		}
		out = append(out, "")
		// Each @ up to the next URL, and the last one of all: a password can hold "://" too.
		segment := rest
		if i+1 < len(schemes) {
			segment = rest[:min(len(rest), schemes[i+1][0]-scheme[1])]
		}
		ends := atSigns(segment)
		if len(ends) == 0 || ends[len(ends)-1] != last {
			ends = append(ends, last)
		}
		addUserinfo(rest, ends)
		// A multi-host URL repeats the userinfo without the scheme: kafka://u:p@h1,u2:p2@h2. A
		// password can hold a comma, so each comma only adds readings.
		for tail := segment; ; {
			var found bool
			if _, tail, found = strings.Cut(tail, ","); !found {
				break
			}
			addUserinfo(tail, atSigns(tail))
		}
	}
	return out, budget >= 0
}

// maxParameterBytes bounds the readings of all secret parameters in one value. Each parameter is
// read up to the next &, so without a bound ?token=a;token=a;... takes quadratic work.
const maxParameterBytes = 1 << 20

// urlParameterSecrets returns the values of the secret parameters in the query and the fragment
// of rest, which starts after the scheme of a URL, in every reading of parameterReadings. It takes
// their length from budget and stops when that is used up.
func urlParameterSecrets(rest string, budget *int) []string {
	start := strings.IndexAny(rest, "?#")
	if start < 0 {
		return nil
	}
	var out []string
	for tail := rest[start:]; ; {
		separator := strings.IndexAny(tail, "?#&;")
		if separator < 0 || *budget < 0 {
			return out
		}
		tail = tail[separator+1:]
		end := strings.IndexAny(tail, "=?#&;")
		if end < 0 || tail[end] != '=' || !isSensitiveParameter(percentDecoded(tail[:end])) {
			continue
		}
		long, _, _ := strings.Cut(tail[end+1:], "&")
		for _, text := range parameterReadings(long) {
			if *budget -= len(text); *budget < 0 {
				return out
			}
			if text == "" {
				continue
			}
			out = append(out, text)
			if plain, err := url.QueryUnescape(text); err == nil && strings.Contains(text, "+") {
				out = append(out, plain)
			}
		}
	}
}

// maxParameterCuts bounds the readings of one parameter value.
const maxParameterCuts = 16

// parameterReadings returns value, which ends at the next &, whole and cut at each character
// that can also end it: a second separator, a fragment, a list or a quote. Only the first
// maxParameterCuts cuts are returned, but always the one at the fragment.
func parameterReadings(value string) []string {
	out := []string{value}
	for at, char := range value {
		if !strings.ContainsRune(";#,\"'", char) {
			continue
		}
		if len(out) > maxParameterCuts {
			if fragment := strings.IndexByte(value, '#'); fragment >= at {
				out = append(out, value[:fragment])
			}
			break
		}
		out = append(out, value[:at])
	}
	return out
}

func atSigns(text string) []int {
	var out []int
	for at, char := range text {
		if char == '@' {
			out = append(out, at)
		}
	}
	return out
}

// percentDecoded returns text unchanged when it is not validly escaped.
func percentDecoded(text string) string {
	if plain, err := url.PathUnescape(text); err == nil {
		return plain
	}
	return text
}

// addConfig adds what c itself passes to a child: its env inputs and every variable it declares.
// It returns the environment that c gives to everything it runs.
func (s *trackerSecrets) addConfig(c *config.Config) *config.Environment {
	load := newOwnedConfigEnvironment(c)
	for name, value := range load.env.Vars {
		s.addVar(name, value)
	}
	visit := func(name, value string) {
		s.declared[name] = append(s.declared[name], value)
		if s.addVar(name, value) {
			s.references = append(s.references, config.ReferencedNames(value)...)
		}
		if resolved := load.env.Interpolate(value); resolved != value {
			s.addVar(name, resolved)
		}
	}
	if !c.VisitDeclaredEnvironment(load.env.Interpolate, visit) {
		s.problem = problemArguments
	}
	// Also the values that load.env lost to a later file or to the process environment: a step
	// can read the file itself.
	load.report.VisitLoaded(visit)
	s.add(c.SopsEnvValues(load.report, load.env)...)
	if load.report.Incomplete() || len(c.UnsealedEnvTargets(load.report)) > 0 {
		s.problem = "an environment input could not be read"
	}
	return load.env
}

// addReferenced adds every declared value of the variables that a registered value refers to, and
// of those that these refer to. A scope can get such a variable from a place that addScopes does
// not follow: a CI step that runs dva passes its own environment, which then wins over each
// declaration. Values of the process environment are left out, since HOME is no secret.
func (s *trackerSecrets) addReferenced() {
	seen := map[string]bool{}
	for len(s.references) > 0 {
		name := s.references[0]
		s.references = s.references[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		for _, value := range s.declared[name] {
			s.add(value)
			s.references = append(s.references, config.ReferencedNames(value)...)
		}
	}
}

func collectTrackerSecrets(configs ...*config.Config) *trackerSecrets {
	s := &trackerSecrets{names: map[string]bool{}, declared: map[string][]string{}, resolved: map[any]bool{}}
	configs = withImportOwners(configs)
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
	environments := map[*config.Config][]*config.Environment{}
	for _, c := range configs {
		environments[c] = append(environments[c], s.addConfig(c))
		// A CI step can read an excluded file itself. Both are collected, since a reference can
		// resolve to another value without that file.
		if full := c.WithCIExcludedEnvFiles(); full != c {
			environments[c] = append(environments[c], s.addConfig(full))
		}
	}
	for _, c := range configs {
		s.addScopes(c, environments)
	}
	s.addReferenced()
	for _, resolved := range s.resolved {
		if !resolved && s.problem == "" {
			s.problem = problemReference
		}
	}
	slices.Sort(s.values)
	s.values = slices.Compact(s.values)
	return s
}
