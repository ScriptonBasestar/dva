package rest

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// maxPages bounds one search.
const maxPages = 50

// Token reads the credential of field from the variable name. The value is never part of an
// error. A token is one word of visible ASCII: a trailing newline would end up in a header.
func Token(lookup func(string) (string, bool), field, name string) (string, error) {
	return credential(lookup, field, name, func(r rune) bool { return r <= ' ' || r >= 0x7f })
}

// Account reads the account name of basic authentication, where a colon would move the rest of
// it into the password.
func Account(lookup func(string) (string, bool), field, name string) (string, error) {
	return credential(lookup, field, name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == ':' })
}

func credential(lookup func(string) (string, bool), field, name string, unusable func(rune) bool) (string, error) {
	value, _ := lookup(name)
	if value == "" {
		return "", tracker.Errorf(tracker.KindAuth, "the environment variable %s (%s) is not set", name, field)
	}
	if strings.ContainsFunc(value, unusable) {
		return "", tracker.Errorf(tracker.KindAuth,
			"the environment variable %s (%s) holds a space, a line break or another character it cannot have", name, field)
	}
	return value, nil
}

// Segment escapes value as one path segment. A dot segment would name another resource.
func Segment(value string) (string, error) {
	for part := range strings.SplitSeq(value, "/") {
		if part == "" || part == "." || part == ".." {
			return "", tracker.Errorf(tracker.KindInvalid, "a project or repository name has an empty or dot segment")
		}
	}
	return url.PathEscape(value), nil
}

var numberFormat = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)

// Number checks an id that is about to become part of a path or a request.
func Number(id string) (string, error) {
	if !numberFormat.MatchString(id) {
		return "", tracker.Errorf(tracker.KindInvalid, "the item id is not a positive number")
	}
	return id, nil
}

var (
	linkPattern = regexp.MustCompile(`<([^<>]*)>([^<]*)`)
	nextPattern = regexp.MustCompile(`(?i);\s*rel\s*=\s*"?next"?\s*(?:[;,]|$)`)
)

// NextLink returns the URL of the next page from the Link header, "" on the last page. The URL
// comes from the server, which must not choose where the credential goes.
func (c *Client) NextLink(response Response) (string, error) {
	for _, value := range response.Header.Values("Link") {
		for _, link := range linkPattern.FindAllStringSubmatch(value, -1) {
			if !nextPattern.MatchString(link[2]) {
				continue
			}
			u, err := url.Parse(link[1])
			if err != nil || !u.IsAbs() || !c.under(u) {
				return "", tracker.Errorf(tracker.KindProtocol, "the next page link leaves base_url")
			}
			return u.String(), nil
		}
	}
	return "", nil
}

// Pages calls page with first and then with each cursor it returns, until it returns "". A
// search that does not end is an error: a partial answer would create a duplicate.
func Pages(first string, page func(cursor string) (next string, err error)) error {
	cursor := first
	for range maxPages {
		next, err := page(cursor)
		if err != nil || next == "" {
			return err
		}
		cursor = next
	}
	return tracker.Errorf(tracker.KindProtocol, "the search has more than %d pages", maxPages)
}

// Fingerprint returns the fingerprint of the last dva-fingerprint line of a body, "" without
// one. Bodies are editable and an excerpt can hold a line of the same shape, so only the last
// line counts.
func Fingerprint(body string) string {
	prefix := tracker.Marker("")
	lines := strings.Split(body, "\n")
	for _, line := range slices.Backward(lines) {
		// A body edited in a browser comes back with CRLF.
		if fingerprint, ok := strings.CutPrefix(strings.TrimRight(line, " \t\r"), prefix); ok {
			return fingerprint
		}
	}
	return ""
}
