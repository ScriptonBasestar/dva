package config

import (
	"os"
	"strings"
)

// UnresolvedMark stands in the result of InterpolateMarked for what only a shell can fill in. YAML
// does not allow this character, so a declared text never holds it.
const UnresolvedMark = "\x00"

// InterpolateMarked is Interpolate, but UnresolvedMark replaces each reference in value that has
// neither a value nor a default, and each start of a shell expansion: $(...), $1, ${NAME:?...} and
// a backquote. A variable whose own value still holds one of these is replaced too, because a shell
// expands it once more. The value of a process environment variable is taken as it is.
func (e *Environment) InterpolateMarked(value string) string {
	m := marker{env: e, unresolved: map[string]bool{}}
	return e.Interpolate(m.mark(value))
}

type marker struct {
	env *Environment
	// unresolved holds the answer for each name. It is true while a name is being read, so a
	// reference that closes a cycle counts as unresolved.
	unresolved map[string]bool
}

// mark returns value with UnresolvedMark in place of everything that Interpolate cannot resolve.
func (m marker) mark(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); {
		switch {
		case value[i] == '`':
			out.WriteString(UnresolvedMark)
			i++
		case value[i] != '$' || i+1 >= len(value):
			out.WriteByte(value[i])
			i++
		case value[i+1] == '{':
			ref, end, ok := parseBracedRef(value, i)
			if !ok {
				// Interpolate keeps the rest of the text from here on.
				out.WriteString(UnresolvedMark)
				i += 2
				continue
			}
			found, resolved := m.env.lookup(ref.name)
			switch {
			case ref.takesDefault(found, resolved):
				out.WriteString(m.mark(ref.def))
			case m.resolves(ref.name):
				out.WriteString(ref.literal)
			default:
				out.WriteString(UnresolvedMark)
			}
			i = end
		default:
			name := scanVarName(value[i+1:])
			switch {
			case name != "" && m.resolves(name):
				// Braces, since a mark or a default can be followed by a name character.
				out.WriteString("${")
				out.WriteString(name)
				out.WriteString("}")
			case name != "":
				out.WriteString(UnresolvedMark)
			case strings.IndexByte("(@*#?!-$0123456789", value[i+1]) >= 0:
				out.WriteString(UnresolvedMark)
				i++ // and the character after the $
			default:
				out.WriteByte('$')
			}
			i += 1 + len(name)
		}
	}
	return out.String()
}

// resolves reports whether name has a value without an unresolved part.
func (m marker) resolves(name string) bool {
	if unresolved, known := m.unresolved[name]; known {
		return !unresolved
	}
	value, ok := m.env.lookup(name)
	if !ok {
		return false
	}
	if process, ok := os.LookupEnv(name); ok && process == value {
		return true
	}
	m.unresolved[name] = true
	m.unresolved[name] = strings.Contains(m.mark(value), UnresolvedMark)
	return !m.unresolved[name]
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
