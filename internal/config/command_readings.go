package config

import (
	"slices"
	"strings"
)

const (
	// maxNestedPairs is how deep pairs follows the value of a pair that is a pair itself:
	// --set=name=value is two deep, and one more is for a wrapper of it.
	maxNestedPairs = 3
	// maxCommandDepth is how often a word of a command is read as a command again. The command
	// itself is the first time, so sh -c "sh -c 'tool --token x'" needs three.
	maxCommandDepth = 4
	// maxCommandBytes bounds the text read plus the values passed on in one readCommand. A
	// command takes one, or three when it holds references. It is far more than the arguments
	// that a person would write.
	maxCommandBytes = 1 << 20
)

// commandReader passes the variables in the arguments of one command to visit.
type commandReader struct {
	visit    func(name, value string)
	reported map[[2]string]bool
	budget   int
	complete bool
}

// visitCommand reads the arguments of a command as declared and, when expand changes them, as
// expanded. text is the string form, or the list form joined with spaces; list is nil for a
// string. The result is false when one of these was not read to the end.
func visitCommand(text string, list []string, expand func(string) string, visit func(name, value string)) bool {
	complete := readCommand(text, list, visit)
	expanded := expand(text)
	if expanded == text {
		return complete
	}
	complete = readCommand(expanded, nil, visit) && complete
	// The runner splits a string first and expands each part, so a quote inside a resolved value
	// is part of the argument, and a shell reads it only after the parts are joined.
	if list == nil {
		list, _ = SplitCommand(text)
	}
	resolved := make([]string, len(list))
	for i, argument := range list {
		resolved[i] = expand(argument)
	}
	return readCommand(strings.Join(resolved, " "), resolved, visit) && complete
}

// readCommand calls visit for every variable in the arguments of a command. The config does not
// say how they will be split: a runner splits a string itself and may join the parts with spaces
// for a shell, a stack plugin joins a list the same way, and a tool may run an argument as a
// command. So the values of every reading are passed on: the arguments as given, the parts of
// SplitCommand, the words of a shell, and the fields between whitespace. Each word that can hold
// a command is read again in the same way.
//
// The result is false when a quote has no end in one reading, or when maxCommandDepth or
// maxCommandBytes was reached: a value can then be missing.
func readCommand(text string, list []string, visit func(name, value string)) bool {
	r := &commandReader{visit: visit, reported: map[[2]string]bool{}, budget: maxCommandBytes, complete: true}
	r.arguments(list)
	seen := map[string]bool{text: true}
	level := []string{text}
	for range maxCommandDepth {
		var found []string
		for _, text := range level {
			found = append(found, r.command(text)...)
			if r.budget < 0 {
				return false
			}
		}
		found = append(found, list...)
		list, level = nil, nil
		for _, word := range found {
			if holdsCommand(word) && !seen[word] {
				seen[word] = true
				level = append(level, word)
			}
		}
		if len(level) == 0 {
			return r.complete
		}
	}
	return false
}

// holdsCommand reports whether a shell would split word.
func holdsCommand(word string) bool { return strings.ContainsAny(word, " \t"+shellBreaks) }

// command reads text in every way and returns the words that it found.
func (r *commandReader) command(text string) []string {
	if !r.spend(len(text)) {
		return nil
	}
	parts, closed := SplitCommand(text)
	words, shellClosed := shellWords(text)
	// The runner drops the quotes before it joins the parts for a shell.
	rejoined, rejoinedClosed := shellWords(strings.Join(parts, " "))
	r.complete = r.complete && closed && shellClosed && rejoinedClosed
	var found []string
	for _, reading := range [][]string{parts, words, rejoined} {
		r.arguments(reading)
		found = append(found, reading...)
	}
	// A field can hold half of a quoted text, so it is not read as a command: the words above
	// cover the same text.
	r.arguments(strings.Fields(text))
	return found
}

// spend takes n bytes from the budget. It returns false when the budget is used up.
func (r *commandReader) spend(n int) bool {
	r.budget -= n
	if r.budget < 0 {
		r.complete = false
	}
	return r.budget >= 0
}

func (r *commandReader) report(name, value string) {
	key := [2]string{name, value}
	if r.spend(len(name)+len(value)) && !r.reported[key] {
		r.reported[key] = true
		r.visit(name, value)
	}
}

// arguments reads one list of arguments: NAME=value, --name=value, --name value and URLs.
func (r *commandReader) arguments(arguments []string) {
	unquote := func(text string) string { return strings.Trim(text, `"'`) }
	for i, argument := range arguments {
		argument = unquote(argument)
		option := strings.TrimLeft(argument, "-")
		if strings.Contains(option, "=") {
			r.pairs(option, unquote)
		} else if option != argument && i+1 < len(arguments) {
			r.report(option, unquote(arguments[i+1]))
		}
		if strings.Contains(argument, "://") {
			r.report("", argument)
		}
		if r.budget < 0 {
			return
		}
	}
}

// pairs reads every NAME=value in text. A comma can end a value or belong to it, so a value is
// read cut at the next comma, cut before the next pair, with every comma that has a backslash
// before it, and, for the first pair, whole.
func (r *commandReader) pairs(text string, unquote func(string) string) {
	for range maxNestedPairs {
		_, inner, found := strings.Cut(text, "=")
		if !found {
			return
		}
		segments := strings.Split(text, ",")
		for i, segment := range segments {
			name, value, found := strings.Cut(segment, "=")
			if !found {
				continue
			}
			readings := []string{value}
			join := func(end int) {
				if end > i+1 {
					readings = append(readings, strings.Join(append([]string{value}, segments[i+1:end]...), ","))
				}
			}
			end := i + 1
			for end < len(segments) && !strings.Contains(segments[end], "=") {
				end++
			}
			join(end)
			// Helm writes a comma inside a value as \, and an = can follow it.
			escaped := i + 1
			for escaped < len(segments) && (strings.HasSuffix(segments[escaped-1], `\`) || !strings.Contains(segments[escaped], "=")) {
				escaped++
			}
			if escaped != end {
				join(escaped)
			}
			if i == 0 {
				readings = append(readings, inner)
			}
			for _, reading := range readings {
				r.report(strings.TrimSpace(name), unquote(reading))
				if strings.Contains(reading, `\`) {
					r.report(strings.TrimSpace(name), unquote(strings.ReplaceAll(reading, `\,`, ",")))
					r.report(strings.TrimSpace(name), unquote(withoutBackslashes(reading)))
				}
			}
			if r.budget < 0 {
				return
			}
		}
		text = inner
	}
}

// withoutBackslashes returns text with each escaped character as itself, as Helm reads it.
func withoutBackslashes(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) {
			i++
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

// shellBreaks are the characters besides a space and a tab that end a word of a shell command
// when they are not quoted. A backquote starts or ends a command of its own.
const shellBreaks = "\r\n;&|<>()`"

// shellWords splits text into words as a POSIX shell does, without any expansion. The operators
// only end a word and are not returned. closed is false when a quote has no end: the rest of
// text is then one word.
func shellWords(text string) (words []string, closed bool) {
	var word strings.Builder
	started := false // also true for an empty word in quotes
	quote := byte(0)
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch {
		case ch == '\\' && quote != '\'' && i+1 < len(text):
			i++
			next := text[i]
			if next == '\n' {
				continue // a line that goes on
			}
			if quote == '"' && !slices.Contains([]byte("$`\"\\"), next) {
				word.WriteByte(ch)
			}
			word.WriteByte(next)
			started = true
		case quote != 0 && ch == quote:
			quote = 0
		case quote != 0:
			word.WriteByte(ch)
		case ch == '\'' || ch == '"':
			quote, started = ch, true
		case strings.IndexByte(" \t"+shellBreaks, ch) >= 0:
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteByte(ch)
			started = true
		}
	}
	if started {
		words = append(words, word.String())
	}
	return words, quote == 0
}
