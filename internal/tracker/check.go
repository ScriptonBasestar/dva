package tracker

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// This file is the remaining-secret check. It shares no code with the masking on purpose, not
// even small helpers: a mistake there must not also blind the check. It decodes what it is
// given and looks for the plain values, where the masking encodes the values and looks for them.

const (
	// checkDepth is how many layers of encoding are undone.
	checkDepth = 2
	// checkBudget bounds the bytes compared, so the outcome depends on the input and not on the
	// speed of the machine.
	checkBudget  int64 = 4 << 30
	checkMinimum       = 8
)

type leakCheck struct {
	secrets []string
	paths   []string // with / as the only separator
	users   []string
	budget  int64
}

func newLeakCheck(secrets []string, paths Paths) *leakCheck {
	c := &leakCheck{budget: checkBudget}
	seen := map[string]bool{}
	keep := func(list *[]string, kind, value string) {
		if !seen[kind+value] {
			seen[kind+value] = true
			*list = append(*list, value)
		}
	}
	for _, secret := range secrets {
		for _, line := range strings.FieldsFunc(secret, func(r rune) bool {
			return r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029'
		}) {
			shown := visible(line)
			for _, value := range []string{line, strings.TrimSpace(line), shown, strings.TrimSpace(shown)} {
				if len(value) >= checkMinimum && strings.TrimSpace(value) != "" {
					keep(&c.secrets, "s", value)
				}
			}
		}
	}
	for i, group := range [][]string{paths.Home, paths.Root, paths.GoModCache, paths.GoPath, paths.Temp} {
		for _, path := range group {
			path = strings.TrimRight(strings.ReplaceAll(path, `\`, "/"), "/")
			drive := len(path) >= 2 && path[1] == ':'
			if !strings.HasPrefix(path, "/") && !drive || drive && len(path) == 2 {
				continue
			}
			for _, path := range []string{path, visible(path)} {
				keep(&c.paths, "p", path)
				if user := path[strings.LastIndexByte(path, '/')+1:]; i == 0 && user != "" {
					keep(&c.users, "u", user)
				}
			}
		}
	}
	return c
}

// passes reports whether text holds no known value. It is false when the budget runs out.
func (c *leakCheck) passes(text string) bool {
	left := c.budget
	return c.inspect(text, checkDepth, &left)
}

func (c *leakCheck) inspect(text string, depth int, left *int64) bool {
	// Decoding can bring back an invisible character that splits a value.
	for _, form := range slices.Compact([]string{text, visible(text)}) {
		*left -= int64(len(form)+1) * int64(len(c.secrets)+len(c.paths)+len(c.users)+1)
		if *left < 0 || c.finds(form) {
			return false
		}
	}
	if depth == 0 {
		return true
	}
	for _, view := range decodedViews(text) {
		if !c.inspect(view, depth-1, left) {
			return false
		}
	}
	return true
}

// visible returns text without the format characters that show nothing, such as a zero-width
// space. Invalid bytes stay as they are.
func visible(text string) string {
	if !strings.ContainsFunc(text, func(r rune) bool { return unicode.Is(unicode.Cf, r) }) {
		return text
	}
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if !unicode.Is(unicode.Cf, r) {
			out = append(out, text[i:i+size]...)
		}
		i += size
	}
	return string(out)
}

func (c *leakCheck) finds(text string) bool {
	for _, secret := range c.secrets {
		if strings.Contains(text, secret) {
			return true
		}
	}
	slashed := strings.ReplaceAll(text, `\`, "/")
	for _, path := range c.paths {
		if everyMatch(slashed, path, func(_, after string) bool { return atEdge(after) }) {
			return true
		}
	}
	for _, user := range c.users {
		if everyMatch(slashed, user, func(before, after string) bool {
			if strings.HasSuffix(before, "/") {
				return atEdge(after)
			}
			last, _ := utf8.DecodeLastRuneInString(before)
			return (before == "" || !partOfName(last) && last != '.') && strings.HasPrefix(after, "/")
		}) {
			return true
		}
	}
	return false
}

// everyMatch reports whether accept holds for the text around any occurrence of value.
func everyMatch(text, value string, accept func(before, after string) bool) bool {
	for from := 0; ; {
		at := strings.Index(text[from:], value)
		if at < 0 {
			return false
		}
		at += from
		if accept(text[:at], text[at+len(value):]) {
			return true
		}
		from = at + 1
	}
}

func partOfName(r rune) bool {
	switch r {
	case '_', '-', '+', '@':
		return true
	}
	return unicode.In(r, unicode.Letter, unicode.Digit, unicode.Mark)
}

// atEdge reports whether a path element is over where after begins. Dots followed by the end of
// a word are punctuation.
func atEdge(after string) bool {
	dots := 0
	for dots < len(after) && after[dots] == '.' {
		dots++
	}
	if dots == len(after) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(after[dots:])
	if dots > 0 && next == '/' {
		return false
	}
	return !partOfName(next)
}

// decodedViews returns text with each supported encoding undone wherever it could apply.
func decodedViews(text string) []string {
	var views []string
	if view := undoPercent(text, false); view != text {
		views = append(views, view)
	}
	if strings.Contains(text, "+") {
		views = append(views, undoPercent(text, true))
	}
	if strings.Contains(text, `\`) {
		views = append(views, undoBackslash(text))
	}
	views = append(views, undoBase64(text, false)...)
	if strings.Contains(text, "\n") {
		views = append(views, undoBase64(text, true)...)
	}
	return views
}

func hexValue(digits string) (rune, bool) {
	var value rune
	for _, c := range []byte(digits) {
		value <<= 4
		switch {
		case c >= '0' && c <= '9':
			value |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			value |= rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			value |= rune(c-'A') + 10
		default:
			return 0, false
		}
	}
	return value, digits != ""
}

func undoPercent(text string, plusIsSpace bool) string {
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		if text[i] == '%' && i+2 < len(text) {
			if value, ok := hexValue(text[i+1 : i+3]); ok {
				out = append(out, byte(value))
				i += 2
				continue
			}
		}
		if plusIsSpace && text[i] == '+' {
			out = append(out, ' ')
			continue
		}
		out = append(out, text[i])
	}
	return string(out)
}

// undoBackslash undoes JSON and Go string escapes. An unknown escape stays as it is.
func undoBackslash(text string) string {
	out := make([]byte, 0, len(text))
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 == len(text) {
			out = append(out, text[i])
			continue
		}
		kind := text[i+1]
		if at := strings.IndexByte(`abfnrtv\"/'`, kind); at >= 0 {
			out = append(out, "\a\b\f\n\r\t\v\\\"/'"[at])
			i++
			continue
		}
		size := map[byte]int{'x': 2, 'u': 4, 'U': 8}[kind]
		if size == 0 || i+2+size > len(text) {
			out = append(out, '\\')
			continue
		}
		value, ok := hexValue(text[i+2 : i+2+size])
		if !ok {
			out = append(out, '\\')
			continue
		}
		i += 1 + size
		if kind == 'x' {
			out = append(out, byte(value))
			continue
		}
		if utf16.IsSurrogate(value) && i+7 <= len(text) && text[i+1:i+3] == `\u` {
			if low, ok := hexValue(text[i+3 : i+7]); ok {
				if joined := utf16.DecodeRune(value, low); joined != unicode.ReplacementChar {
					value = joined
					i += 6
				}
			}
		}
		out = utf8.AppendRune(out, value)
	}
	return string(out)
}

// undoBase64 decodes every run of base64 characters at each of the four positions a group can
// start at. The alphabets are read as one. joinLines also reads across line breaks, for output
// wrapped at a fixed width.
func undoBase64(text string, joinLines bool) []string {
	var views [4][]byte
	var run []byte
	flush := func() {
		for start := range views {
			for i := start; i+1 < len(run); i += 4 {
				group := run[i:min(i+4, len(run))]
				views[start] = append(views[start], group[0]<<2|group[1]>>4)
				if len(group) > 2 {
					views[start] = append(views[start], group[1]<<4|group[2]>>2)
				}
				if len(group) > 3 {
					views[start] = append(views[start], group[2]<<6|group[3])
				}
			}
			if len(run) > 0 {
				views[start] = append(views[start], '\n')
			}
		}
		run = run[:0]
	}
	for i := range len(text) {
		c := text[i]
		switch {
		case c >= 'A' && c <= 'Z':
			run = append(run, c-'A')
		case c >= 'a' && c <= 'z':
			run = append(run, c-'a'+26)
		case c >= '0' && c <= '9':
			run = append(run, c-'0'+52)
		case c == '+' || c == '-':
			run = append(run, 62)
		case c == '/' || c == '_':
			run = append(run, 63)
		case c == '\n' && joinLines:
		default:
			flush()
		}
	}
	flush()
	decoded := make([]string, len(views))
	for i, view := range views {
		decoded[i] = string(view)
	}
	return decoded
}
