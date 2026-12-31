package tracker

import (
	"encoding/base64"
	"encoding/json"
	"math/rand/v2"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

var (
	oracleStd = regexp.MustCompile(`[A-Za-z0-9+/]{8,}`)
	oracleURL = regexp.MustCompile(`[A-Za-z0-9_-]{8,}`)
)

// oracleFinds looks for needle with the standard library's decoders. It is independent of the
// check it judges.
func oracleFinds(text, needle string, depth int) bool {
	if strings.Contains(text, needle) {
		return true
	}
	if depth == 0 {
		return false
	}
	var views []string
	if view, err := url.QueryUnescape(text); err == nil {
		views = append(views, view)
	}
	if view, err := url.PathUnescape(text); err == nil {
		views = append(views, view)
	}
	var unquoted string
	if json.Unmarshal([]byte(`"`+text+`"`), &unquoted) == nil {
		views = append(views, unquoted)
	}
	for _, alphabet := range []struct {
		runs     *regexp.Regexp
		encoding *base64.Encoding
	}{{oracleStd, base64.RawStdEncoding}, {oracleURL, base64.RawURLEncoding}} {
		for _, run := range alphabet.runs.FindAllString(text, -1) {
			for start := range 4 {
				rest := run[start:]
				if len(rest)%4 == 1 {
					rest = rest[:len(rest)-1]
				}
				if view, err := alphabet.encoding.DecodeString(rest); err == nil {
					views = append(views, string(view))
				}
			}
		}
	}
	for _, view := range views {
		if view != text && oracleFinds(view, needle, depth-1) {
			return true
		}
	}
	return false
}

func requireClean(t *testing.T, excerpt Excerpt, secret string) {
	t.Helper()
	if excerpt.Withheld {
		if excerpt.Text != Withheld {
			t.Fatalf("withheld excerpt still has text: %q", excerpt.Text)
		}
		return
	}
	if !newLeakCheck([]string{secret}, Paths{}).passes(excerpt.Text) {
		t.Fatalf("excerpt fails the check: secret %q, excerpt %q", secret, excerpt.Text)
	}
	if oracleFinds(excerpt.Text, secret, checkDepth) {
		t.Fatalf("excerpt holds the secret: secret %q, excerpt %q", secret, excerpt.Text)
	}
}

var propertyEncodings = []struct {
	name   string
	encode func(string) string
}{
	{"raw", func(s string) string { return s }},
	{"go quoted", strconv.Quote},
	{"json", func(s string) string { data, _ := json.Marshal(s); return string(data) }},
	{"query", url.QueryEscape},
	{"path", url.PathEscape},
	{"userinfo", func(s string) string { return url.UserPassword("app", s).String() }},
	{"base64", func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }},
	{"base64 url", func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }},
	{"basic auth", func(s string) string { return base64.StdEncoding.EncodeToString([]byte("user:" + s)) }},
	{"basic auth with tail", func(s string) string { return base64.StdEncoding.EncodeToString([]byte("me:" + s + ":x")) }},
}

func TestNoSecretInOutboundExcerpt(t *testing.T) {
	random := rand.New(rand.NewPCG(647, 1))
	text := func(alphabet string, length int) string {
		runes := []rune(alphabet)
		var out strings.Builder
		for range length {
			out.WriteRune(runes[random.IntN(len(runes))])
		}
		return out.String()
	}
	const (
		secretAlphabet = `abcXYZ0189+/=_-"\&%$#@:;<>?!~ é`
		aroundAlphabet = "abc XYZ/:=\"'\\%.-\n"
	)
	for range 3000 {
		secret := strings.TrimSpace(text(secretAlphabet, 8+random.IntN(40)))
		if len(secret) < minSecretBytes {
			continue
		}
		value := secret
		for range 1 + random.IntN(2) {
			value = propertyEncodings[random.IntN(len(propertyEncodings))].encode(value)
		}
		input := text(aroundAlphabet, random.IntN(40)) + value + text(aroundAlphabet, random.IntN(40))
		redactor := NewRedactor([]string{secret}, Paths{}, false)
		requireClean(t, redactor.MessageExcerpt(input), secret)
		requireClean(t, redactor.LogExcerpt(input, 1+random.IntN(5)), secret)
	}
}

// One layer of a listed encoding is masked, so the rest of the message survives.
func TestListedEncodingsAreMaskedNotWithheld(t *testing.T) {
	const secret = `SYNTH"et\ic&value/1+2`
	redactor := NewRedactor([]string{secret}, Paths{}, false)
	for _, encoding := range propertyEncodings {
		got := redactor.MessageExcerpt("before " + encoding.encode(secret) + " after")
		if got.Withheld || !strings.HasPrefix(got.Text, "before ") || !strings.HasSuffix(got.Text, " after") ||
			!strings.Contains(got.Text, redacted) {
			t.Errorf("%s: got %+v", encoding.name, got)
		}
	}
}

func FuzzExcerpt(f *testing.F) {
	const secret = "SYNTHETIC-fuzz-secret"
	f.Add(secret, "error: "+secret)
	for _, encoding := range propertyEncodings {
		f.Add(secret, "error: "+encoding.encode(secret)+" end")
		f.Add(secret, "error: "+base64.StdEncoding.EncodeToString([]byte(encoding.encode(secret))))
	}
	f.Add(`p"a\ss&w0rd`, `parse "postgres://app:p\"a\\ss&w0rd@db/app"`)
	f.Add("line one of it\nline two of it", "x line two of it y")
	f.Fuzz(func(t *testing.T, secret, text string) {
		if !utf8.ValidString(secret) || strings.ContainsAny(secret, "\r\n\uFFFD") ||
			secret != strings.TrimSpace(secret) || len(secret) < minSecretBytes {
			t.Skip("not a single-line secret long enough to be masked")
		}
		redactor := NewRedactor([]string{secret}, Paths{}, false)
		requireClean(t, redactor.MessageExcerpt(text), secret)
		requireClean(t, redactor.LogExcerpt(text, maxLogLines), secret)
	})
}
