package config

import (
	"os"
	"strings"
)

// UnresolvedMark stands in the result of InterpolateMarked for what only a shell can fill in. YAML
// does not allow this character, so a declared text never holds it.
const UnresolvedMark = "\x00"

// shellParameters are the characters that start a shell expansion after a $, besides a name and {.
const shellParameters = "(@*#?!-$0123456789"

// InterpolateMarked is Interpolate, but UnresolvedMark replaces each reference in value that has
// neither a value nor a default, and each shell expansion: $(...), $1, ${NAME:?...} and `...`. The
// references in the value of a variable are resolved too, because a shell expands them once more.
// The value of a process environment variable is taken as it is.
func (e *Environment) InterpolateMarked(value string) string {
	return e.interpolateMarked(value, map[string]bool{})
}

// interpolateMarked does the work. open holds the names whose values are being read: a reference
// that closes a cycle has no value.
func (e *Environment) interpolateMarked(value string, open map[string]bool) string {
	variable := func(name string) string {
		found, ok := e.lookup(name)
		if process, set := os.LookupEnv(name); ok && set && process == found {
			return found
		}
		if !ok || open[name] {
			return UnresolvedMark
		}
		open[name] = true
		defer delete(open, name)
		return e.interpolateMarked(found, open)
	}
	var out strings.Builder
	for i := 0; i < len(value); {
		rest := value[i:]
		switch {
		case rest[0] == '`':
			out.WriteString(UnresolvedMark)
			i += 1 + through(rest[1:], "`")
		case rest[0] != '$' || len(rest) == 1:
			out.WriteByte(rest[0])
			i++
		case rest[1] == '{':
			ref, end, ok := parseBracedRef(value, i)
			if !ok {
				out.WriteString(UnresolvedMark)
				i += through(rest, "}")
				continue
			}
			if ref.takesDefault(e.lookup(ref.name)) {
				out.WriteString(e.interpolateMarked(ref.def, open))
			} else {
				out.WriteString(variable(ref.name))
			}
			i = end
		case rest[1] == '(':
			out.WriteString(UnresolvedMark)
			i += substitutionEnd(rest)
		case strings.IndexByte(shellParameters, rest[1]) >= 0:
			out.WriteString(UnresolvedMark)
			i += 2
		default:
			name := scanVarName(rest[1:])
			if name == "" {
				out.WriteByte('$')
			} else {
				out.WriteString(variable(name))
			}
			i += 1 + len(name)
		}
	}
	return out.String()
}

// through returns the length of text up to and with the first end, or all of it without one.
func through(text, end string) int {
	if at := strings.Index(text, end); at >= 0 {
		return at + len(end)
	}
	return len(text)
}

// substitutionEnd returns the length of the $(...) that text starts with. A parenthesis in quotes
// counts too, so the end can be off, but the mark before it stays.
func substitutionEnd(text string) int {
	depth := 0
	for i := range len(text) {
		switch text[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}

// HasReference reports whether value holds a variable reference or a shell expansion.
func HasReference(value string) bool {
	if strings.Contains(value, "`") || len(ReferencedNames(value)) > 0 {
		return true
	}
	for i := range len(value) - 1 {
		if value[i] == '$' && strings.IndexByte("{"+shellParameters, value[i+1]) >= 0 {
			return true
		}
	}
	return false
}

// ReferencedNames returns the name after each $ and ${ in value, also inside a default.
func ReferencedNames(value string) []string {
	var names []string
	for {
		_, rest, found := strings.Cut(value, "$")
		if !found {
			return names
		}
		value = rest
		if name := scanVarName(strings.TrimPrefix(rest, "{")); name != "" {
			names = append(names, name)
		}
	}
}
