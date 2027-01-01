package cli

import (
	"cmp"
	"maps"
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
	// declared holds the names that a config gives a value of its own, and references the names
	// that are the whole value of a secret variable.
	declared   map[string]bool
	references []string
}

const (
	problemArguments = "the arguments of a command have a quote without an end, or are too long or too deeply nested"
	problemArgument  = "an argument of a command holds a variable reference or a shell expansion"
	problemReference = "a secret variable or a URL holds a reference that can have another value when a command runs"
)

// sensitiveName matches the upper-case name of a variable or of a URL parameter that holds a
// credential. docs/76-issue-tracker-secret-names.md owns this list. PASS covers PASSWORD and
// PASSPHRASE. PAT and SIG count only as a whole word, so PATH and DESIGN are no match.
var sensitiveName = regexp.MustCompile(
	`TOKEN|SECRET|PASS|PWD|KEY|CREDENTIAL|AUTH|DSN|WEBHOOK|JWT|SIGNATURE|(^|[^A-Z0-9])(PAT|SIG)([^A-Z0-9]|$)`)

// plainReference matches a value that is one $NAME or ${NAME}.
var plainReference = regexp.MustCompile(`^\$(?:([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)\})$`)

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
func (s *trackerSecrets) addConfig(c *config.Config) {
	load := newOwnedConfigEnvironment(c)
	for name, value := range load.env.Vars {
		s.addVar(name, value)
	}
	visit := func(name, value string) {
		s.addDeclared(name, value)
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
}

// addDeclared adds a variable or an argument as it is declared. Only this text decides whether the
// list is complete: what a reference resolves to can differ for each command, stack entry, plan
// and CI step. So a URL with a reference counts as secret even without a visible credential. An
// argument has an empty name when it holds a reference.
func (s *trackerSecrets) addDeclared(name, value string) {
	secret := s.addVar(name, value)
	target := ""
	if match := plainReference.FindStringSubmatch(value); match != nil {
		target = match[1] + match[2]
	}
	// NAME: ${NAME} only passes the variable on.
	if target == "" || target != name {
		s.declared[name] = true
	}
	switch {
	case !config.HasReference(value):
	case name == "":
		s.problem = problemArgument
	case secret && target != "":
		s.references = append(s.references, target)
	case secret || resemblesURL(value):
		s.problem = cmp.Or(s.problem, problemReference)
	}
}

// variableParameter matches a parameter whose name ends in a reference: $NAME=, ${NAME}=, $(x)=.
var variableParameter = regexp.MustCompile("(\\$[A-Za-z_][A-Za-z0-9_]*|[})`])=")

// resemblesURL reports whether value, which holds a reference, can be a part of a URL with a
// credential. A reference can stand for the scheme (${SCHEME}://app:$B@db), for everything before
// the username (${BASE}app:$B@db) or for the userinfo itself (http://$HOST/). It can also hold the
// start of the query (${BASE}&token=$B), so value is read as if it began inside one. Without
// "://", "@" or such a parameter in its text, as in $A$B, value is not recognized.
func resemblesURL(value string) bool {
	budget := maxParameterBytes
	return strings.Contains(value, "://") || strings.Contains(value, "@") ||
		variableParameter.MatchString(value) ||
		len(urlParameterSecrets("?"+value, &budget)) > 0 || budget < 0
}

// addReferences adds the process variables that secret variables refer to. The list is incomplete
// when a config declares such a name too or when it is not set.
func (s *trackerSecrets) addReferences() {
	for _, name := range s.references {
		value, set := os.LookupEnv(name)
		s.add(value)
		if s.declared[name] || !set {
			s.problem = cmp.Or(s.problem, problemReference)
		}
	}
}

// withImportOwners returns configs followed by the configs that own what these import, without
// repeats. An imported command, plan or provision profile runs in the environment of its owner.
func withImportOwners(configs []*config.Config) []*config.Config {
	var out []*config.Config
	seen := map[*config.Config]bool{}
	for queue := slices.Clone(configs); len(queue) > 0; {
		c := queue[0]
		queue = queue[1:]
		if c == nil || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
		for _, name := range slices.Sorted(maps.Keys(c.Interaction)) {
			queue = append(queue, c.Interaction[name].OwnerConfig(c))
		}
		for _, name := range slices.Sorted(maps.Keys(c.Plans)) {
			queue = append(queue, c.Plans[name].OwnerConfig(c))
		}
		for _, name := range slices.Sorted(maps.Keys(c.Provision.Profiles)) {
			queue = append(queue, c.Provision.ProfileOwner(name, c))
		}
	}
	return out
}

func collectTrackerSecrets(configs ...*config.Config) *trackerSecrets {
	s := &trackerSecrets{names: map[string]bool{}, declared: map[string]bool{}}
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
	for _, c := range configs {
		s.addConfig(c)
		// A CI step can read an excluded file itself. Both are collected, since a reference can
		// resolve to another value without that file.
		if full := c.WithCIExcludedEnvFiles(); full != c {
			s.addConfig(full)
		}
	}
	s.addReferences()
	slices.Sort(s.values)
	s.values = slices.Compact(s.values)
	return s
}
