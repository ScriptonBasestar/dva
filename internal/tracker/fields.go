package tracker

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The formats of docs/76-issue-tracker-fields.md. A value outside its format is not sent.
var (
	projectKeyFormat = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	labelFormat      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,49}$`)
	ciNameFormat     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	categoryFormat   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	schemaPathFormat = regexp.MustCompile(`^(?:\(root\)|[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*)$`)
	commitFormat     = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	runIDFormat      = regexp.MustCompile(`^[0-9a-f]{8,32}$`)
	versionFormat    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.+_-]{0,63}$`)
	exitStatusFormat = regexp.MustCompile(`^exit status ([0-9]{1,10})$`)
)

const (
	maxNameBytes = 200
	maxURLBytes  = 2048
)

var statuses = map[Source][]string{
	SourceCI:       {"failed", "timed_out"},
	SourceValidate: {"error", "warning"},
	SourceDoctor:   {"failed"},
}

func matching(format *regexp.Regexp, value string) string {
	if !format.MatchString(value) {
		return ""
	}
	return value
}

func ciName(value string) string {
	if len(value) > maxNameBytes {
		return ""
	}
	return matching(ciNameFormat, value)
}

func scopeOf(p Problem) string {
	if p.Source != SourceCI {
		return "-"
	}
	if ciName(p.Profile) == "" {
		return ""
	}
	if p.Subproject == "" {
		return p.Profile
	}
	if ciName(p.Subproject) == "" {
		return ""
	}
	return p.Profile + "@" + p.Subproject
}

func subjectOf(p Problem) string {
	switch p.Source {
	case SourceCI:
		if p.Step == "" {
			return "(profile)"
		}
		return ciName(p.Step)
	case SourceValidate:
		switch {
		case p.SchemaPath != "" && len(p.SchemaPath) <= maxNameBytes && schemaPathFormat.MatchString(p.SchemaPath):
			return "schema:" + p.SchemaPath
		case p.SchemaPath != "":
			return "schema:(other)"
		case p.Category != "":
			return matching(categoryFormat, p.Category)
		}
		return "config"
	case SourceDoctor:
		if len(p.Check) <= maxNameBytes && utf8.ValidString(p.Check) && !strings.ContainsFunc(p.Check, unprintable) {
			return p.Check
		}
	}
	return ""
}

// rawScope and rawSubject return the names before their format is checked.
func rawScope(p Problem) string {
	if p.Source != SourceCI || p.Subproject == "" {
		return p.Profile
	}
	return p.Profile + "@" + p.Subproject
}

func rawSubject(p Problem) string {
	switch p.Source {
	case SourceCI:
		return p.Step
	case SourceValidate:
		if p.SchemaPath != "" {
			return "schema:" + p.SchemaPath
		}
		return p.Category
	}
	return p.Check
}

// ownSubject reports whether the subject is a word of DVA and not a name from the configuration.
func ownSubject(p Problem) bool {
	switch p.Source {
	case SourceCI:
		return p.Step == ""
	case SourceValidate:
		return p.SchemaPath == "" || subjectOf(p) == "schema:(other)"
	}
	return false
}

func unprintable(r rune) bool { return !unicode.IsPrint(r) }

func statusOf(p Problem) string {
	if !slices.Contains(statuses[p.Source], p.Status) {
		return ""
	}
	return p.Status
}

func exitCodeOf(p Problem) *int {
	match := exitStatusFormat.FindStringSubmatch(p.Message)
	if p.Source != SourceCI || match == nil {
		return nil
	}
	code, err := strconv.Atoi(match[1])
	if err != nil {
		return nil
	}
	return &code
}

func runURL(value string, plainHTTP bool) string {
	parsed := webURL(value)
	if parsed == nil || parsed.Scheme != "https" && !plainHTTP || strings.ContainsAny(value, "?#") {
		return ""
	}
	return value
}

func previousURL(value string) string {
	if webURL(value) == nil {
		return ""
	}
	return value
}

// webURL parses an absolute http or https URL without userinfo, spaces or control characters.
func webURL(value string) *url.URL {
	if len(value) > maxURLBytes || !utf8.ValidString(value) || strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unprintable(r)
	}) {
		return nil
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil
	}
	return parsed
}
