package jira

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// maxUnits keeps a body under the 32,767 characters Jira accepts, markup included.
const maxUnits = 32000

// block is a paragraph or a fenced excerpt of the body the engine renders.
type block struct {
	code bool
	text string
}

// blocks splits a body at its blank lines and backtick fences.
func blocks(body string) []block {
	var out []block
	var paragraph []string
	flush := func() {
		if len(paragraph) > 0 {
			out = append(out, block{text: strings.Join(paragraph, "\n")})
			paragraph = nil
		}
	}
	lines := strings.Split(body, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		switch {
		case len(line) >= 3 && strings.Trim(line, "`") == "":
			flush()
			end := i + 1
			for end < len(lines) && lines[end] != line {
				end++
			}
			out = append(out, block{code: true, text: strings.Join(lines[i+1:end], "\n")})
			i = end
		case line == "":
			flush()
		default:
			paragraph = append(paragraph, line)
		}
	}
	flush()
	return out
}

// render turns a body into what the deployment stores: an ADF document on Cloud, wiki markup
// on Data Center. An excerpt is cut in its middle until the result fits, so that the marker,
// which comes last, always arrives.
func (a *adapter) render(body string) any {
	parts := blocks(body)
	limit := 0
	for _, part := range parts {
		if part.code {
			limit = max(limit, utf8.RuneCountInString(part.text))
		}
	}
	for {
		cut := slices.Clone(parts)
		for i := range cut {
			if cut[i].code {
				cut[i].text = shorten(cut[i].text, limit)
			}
		}
		var out any
		var size int
		if a.options.Cloud {
			doc := document(cut)
			out, size = doc, units(encoded(doc))
		} else {
			markup := wiki(cut)
			out, size = markup, units(markup)
		}
		if size <= maxUnits || limit == 0 {
			return out
		}
		limit = max(0, limit-(size-maxUnits))
	}
}

// shorten keeps limit runes of value, half from each end.
func shorten(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	head := limit / 2
	return string(runes[:head]) + "\n[cut]\n" + string(runes[len(runes)-(limit-head):])
}

// units counts the characters as Jira, a Java program, does.
func units(value string) int {
	n := 0
	for _, r := range value {
		n += utf16.RuneLen(r)
	}
	return n
}

func encoded(doc node) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(doc); err != nil {
		return ""
	}
	return out.String()
}

// node is a node of the Atlassian Document Format.
type node struct {
	Type    string `json:"type"`
	Version int    `json:"version,omitempty"`
	Text    string `json:"text,omitempty"`
	Content []node `json:"content,omitempty"`
}

// document builds ADF. Jira refuses an empty text node.
func document(parts []block) node {
	doc := node{Type: "doc", Version: 1}
	for _, part := range parts {
		if part.code {
			code := node{Type: "codeBlock"}
			if part.text != "" {
				code.Content = []node{{Type: "text", Text: part.text}}
			}
			doc.Content = append(doc.Content, code)
			continue
		}
		paragraph := node{Type: "paragraph"}
		for i, line := range strings.Split(part.text, "\n") {
			if i > 0 {
				paragraph.Content = append(paragraph.Content, node{Type: "hardBreak"})
			}
			if line != "" {
				paragraph.Content = append(paragraph.Content, node{Type: "text", Text: line})
			}
		}
		doc.Content = append(doc.Content, paragraph)
	}
	return doc
}

var inlineNodes = []string{"text", "hardBreak", "mention", "emoji", "inlineCard", "status", "date", "mediaInline"}

// lines reads the text of ADF. Text nodes of one block are joined as they are: an edit can
// split a line, the marker too, into several.
func (n node) lines() string {
	switch n.Type {
	case "text":
		return n.Text
	case "hardBreak":
		return "\n"
	}
	var out strings.Builder
	for _, child := range n.Content {
		out.WriteString(child.lines())
		if !slices.Contains(inlineNodes, child.Type) {
			out.WriteString("\n")
		}
	}
	return out.String()
}

var (
	// wikiEscapes disarms macros, links, mentions ([~user] notifies) and embedded images.
	wikiEscapes = strings.NewReplacer(`\`, `&#92;`, `{`, `\{`, `[`, `\[`, `!`, `\!`)
	// wikiClosers would end the block that holds an excerpt.
	wikiClosers = regexp.MustCompile(`(?i)\{(noformat|code)`)
)

func wiki(parts []block) string {
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.code {
			out = append(out, "{noformat}\n"+wikiClosers.ReplaceAllString(part.text, "{ $1")+"\n{noformat}")
			continue
		}
		out = append(out, wikiEscapes.Replace(part.text))
	}
	return strings.Join(out, "\n\n")
}

// plain returns the text of a description, "" for none.
func (a *adapter) plain(description json.RawMessage) (string, error) {
	if len(description) == 0 || string(description) == "null" {
		return "", nil
	}
	var err error
	if a.options.Cloud {
		var doc node
		if err = json.Unmarshal(description, &doc); err == nil {
			return doc.lines(), nil
		}
	} else {
		var markup string
		if err = json.Unmarshal(description, &markup); err == nil {
			return markup, nil
		}
	}
	return "", tracker.Errorf(tracker.KindProtocol, "a description is not in the format of the deployment")
}
