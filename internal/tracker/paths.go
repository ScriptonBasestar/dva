package tracker

import (
	"go/build"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// LocalPaths returns the known paths of this machine for a config root. It reads the environment
// and resolves symlinks. It starts no process.
func LocalPaths(roots ...string) Paths {
	var home []string
	if dir, err := os.UserHomeDir(); err == nil {
		home = append(home, dir)
	}
	home = append(home, os.Getenv("USERPROFILE"))
	goPath := filepath.SplitList(build.Default.GOPATH)
	modCache := []string{os.Getenv("GOMODCACHE")}
	for _, dir := range goPath {
		modCache = append(modCache, filepath.Join(dir, "pkg", "mod"))
	}
	return Paths{
		Root:       spellings(roots),
		GoModCache: spellings(modCache),
		GoPath:     spellings(goPath),
		Temp:       spellings([]string{os.Getenv("TMPDIR"), os.TempDir()}),
		Home:       spellings(home),
	}
}

func spellings(paths []string) []string {
	var out []string
	add := func(path string) {
		if path != "" && !slices.Contains(out, path) {
			out = append(out, path)
		}
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		add(filepath.Clean(path))
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			add(resolved)
		}
	}
	return out
}

var drivePrefix = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

func isWindowsPath(path string) bool {
	return drivePrefix.MatchString(path) || strings.HasPrefix(path, `\\`)
}

// trimPath drops trailing separators. It returns "" for a path that cannot be searched for: a
// relative one, or a file system root, which every absolute path starts with.
func trimPath(path string) string {
	windows := isWindowsPath(path)
	if !windows && !strings.HasPrefix(path, "/") {
		return ""
	}
	if !windows {
		return strings.TrimRight(path, "/")
	}
	path = strings.TrimRight(path, `\/`)
	if len(path) <= len("C:") {
		return ""
	}
	return path
}

// userNames returns the last element of each home directory.
func userNames(homes []string) []string {
	var names []string
	for _, home := range homes {
		home = trimPath(home)
		if home == "" {
			continue
		}
		separators := "/"
		if isWindowsPath(home) {
			separators = `\/`
		}
		if name := home[strings.LastIndexAny(home, separators)+1:]; !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// pathForm is one way a known path is written.
type pathForm struct {
	text string
	// placeholder is empty for the config root, whose paths become relative.
	placeholder string
	separators  []string
	encoded     bool
}

// pathForms lists the forms of every known path, longest first: the module cache lies under the
// home directory and must be recognised before it.
func pathForms(paths Paths) []pathForm {
	var forms []pathForm
	add := func(form pathForm) {
		if !slices.ContainsFunc(forms, func(f pathForm) bool { return f.text == form.text }) {
			forms = append(forms, form)
		}
	}
	for _, kind := range []struct {
		values      []string
		placeholder string
	}{
		{paths.Root, ""},
		{paths.GoModCache, "<gomodcache>"},
		{paths.GoPath, "<gopath>"},
		{paths.Temp, "<tmp>"},
		{paths.Home, "<home>"},
	} {
		for _, value := range kind.values {
			if value = trimPath(value); value == "" {
				continue
			}
			encoded := func(text string, separators ...string) {
				add(pathForm{text, kind.placeholder, separators, true})
			}
			slashed, raw := value, []string{"/"}
			if isWindowsPath(value) {
				slashed, raw = strings.ReplaceAll(value, `\`, "/"), []string{`\`, "/"}
			}
			add(pathForm{value, kind.placeholder, raw, false})
			escaped := []string{`\\`, "/"}
			encoded(quotedBody(value), escaped...)
			encoded(jsonBody(value, true), escaped...)
			encoded(jsonBody(value, false), escaped...)
			encoded(slashed, "/")
			encoded((&url.URL{Path: slashed}).EscapedPath(), "/")
			for _, whole := range []string{value, slashed} {
				encoded(url.PathEscape(whole), "%2F", "%5C", "/")
				encoded(url.QueryEscape(whole), "%2F", "%5C", "/")
			}
		}
	}
	sort.SliceStable(forms, func(i, j int) bool { return len(forms[i].text) > len(forms[j].text) })
	return forms
}

func (f pathForm) rewrite(segments []segment) []segment {
	var out []segment
	for i, s := range segments {
		if s.fixed {
			out = append(out, s)
			continue
		}
		beforeFixed := i+1 < len(segments)
		rest, from := s.text, 0
		for {
			at := strings.Index(rest[from:], f.text)
			if at < 0 {
				break
			}
			at += from
			after := rest[at+len(f.text):]
			if !endsElement(after) {
				from = at + 1
				continue
			}
			out = append(out, segment{text: rest[:at]})
			placeholder := f.placeholder
			if placeholder == "" {
				placeholder, after = f.relative(after, beforeFixed)
			}
			out = append(out, segment{placeholder, true})
			rest, from = after, 0
		}
		out = append(out, segment{text: rest})
	}
	return out
}

// relative drops the separators after the config root, so what follows is a relative path. The
// root by itself is ".".
func (f pathForm) relative(after string, beforeFixed bool) (string, string) {
	rest := after
	for trimmed := true; trimmed; {
		trimmed = false
		for _, separator := range f.separators {
			if cut, found := strings.CutPrefix(rest, separator); found {
				rest, trimmed = cut, true
			}
		}
	}
	first, _ := utf8.DecodeRuneInString(rest)
	named := rest != "" && (isElementRune(first) || first == '.' || first == '%')
	if len(rest) < len(after) && (named || rest == "" && beforeFixed) {
		return "", rest
	}
	return ".", after
}

// isElementRune reports a character that continues a path element. A dot is decided by what
// follows it.
func isElementRune(c rune) bool {
	return unicode.IsLetter(c) || unicode.IsDigit(c) || unicode.IsMark(c) || strings.ContainsRune("_-+@", c)
}

// endsElement reports whether a path element ends right before rest. Dots at the end of a
// sentence do not extend it, and a percent escape counts as the character it stands for.
func endsElement(rest string) bool {
	if rest == "" {
		return true
	}
	if rest[0] == '%' && len(rest) >= 3 {
		if c, err := strconv.ParseUint(rest[1:3], 16, 8); err == nil {
			return c < utf8.RuneSelf && !isElementRune(rune(c)) && c != '.'
		}
	}
	after := strings.TrimLeft(rest, ".")
	if after == "" {
		return true
	}
	c, _ := utf8.DecodeRuneInString(after)
	if len(after) < len(rest) && (c == '/' || c == '\\') {
		return false
	}
	return !isElementRune(c)
}

// rewriteUnknownPaths turns other absolute paths into <abs>/<last element>, as a best effort.
// before is the end of the text already written.
func (r *Redactor) rewriteUnknownPaths(text, before string) string {
	var out strings.Builder
	for i := 0; i < len(text); {
		previous := before
		if i > 0 {
			previous = text[max(0, i-4):i]
		}
		start, windows := absoluteStart(text[i:], previous, i == 0 && before != "")
		if start < 0 {
			skip := 1
			// The host and path of a URL are not a local path.
			if strings.HasPrefix(text[i:], "//") {
				skip = pathLength(text[i:], false)
			}
			out.WriteString(text[i : i+skip])
			i += skip
			continue
		}
		out.WriteString(text[i : i+start])
		i += start
		path := text[i : i+pathLength(text[i:], windows)]
		path = strings.TrimRight(path, ".")
		if wrappedBase64.MatchString(path) && endsElement(text[i+len(path):]) {
			out.WriteString(path)
		} else {
			out.WriteString(r.shortenPath(path, windows))
		}
		i += len(path)
	}
	return out.String()
}

// wrappedBase64 is a full line of wrapped base64 that happens to start with a slash.
var wrappedBase64 = regexp.MustCompile(`^[A-Za-z0-9+/]{60,}$`)

// absoluteStart returns the offset in text where an absolute path starts, or -1. The offset is
// not zero only for the slashes of file:///path.
func absoluteStart(text, previous string, afterFixed bool) (int, bool) {
	last, _ := utf8.DecodeLastRuneInString(previous)
	inWord := previous != "" && (isElementRune(last) || strings.ContainsRune(".~%", last)) || afterFixed
	if text[0] != '/' {
		if len(text) > 2 && text[1] == ':' && drivePrefix.MatchString(text) && !inWord {
			return 0, true
		}
		return -1, false
	}
	slashes := len(text) - len(strings.TrimLeft(text, "/"))
	switch {
	case slashes >= 3 && last == ':':
		if drivePrefix.MatchString(text[slashes:]) {
			return slashes, true
		}
		return slashes - 1, false
	case slashes > 1:
		return -1, false
	case inWord && !flagBefore(previous):
		return -1, false
	case last == '<' || last == ']' || strings.HasSuffix(previous, "64,") || tagEnd.MatchString(previous):
		// A closing tag, a mask or placeholder the text already had, and base64 data URI payload.
		return -1, false
	}
	return 0, false
}

var tagEnd = regexp.MustCompile(`[A-Za-z]>$`)

// flagBefore reports a one-letter compiler flag written against its path, as in -L/usr/lib.
func flagBefore(previous string) bool {
	n := len(previous)
	if n < 2 || previous[n-2] != '-' || !unicode.IsLetter(rune(previous[n-1])) {
		return false
	}
	return n == 2 || strings.IndexByte(" \t\n\"'=,", previous[n-3]) >= 0
}

func pathLength(text string, windows bool) int {
	for i, c := range text {
		drive := windows && i == 1 && c == ':'
		if !isElementRune(c) && !strings.ContainsRune("/.%~", c) && !drive && (!windows || c != '\\') {
			return i
		}
	}
	return len(text)
}

func (r *Redactor) shortenPath(path string, windows bool) string {
	names := path
	if windows {
		names = path[len("C:"):]
	}
	elements := strings.FieldsFunc(names, func(c rune) bool { return c == '/' || windows && c == '\\' })
	if len(elements) == 0 {
		return path
	}
	for _, element := range elements[:len(elements)-1] {
		// Dropping this element would hide a username from the check, which then would release
		// the text. Leave the decision to the check.
		for _, user := range r.users {
			if element == user || element == url.PathEscape(user) {
				return path
			}
		}
	}
	short := "<abs>/" + elements[len(elements)-1]
	if strings.HasSuffix(path, "/") || windows && strings.HasSuffix(path, `\`) {
		short += "/"
	}
	return short
}
