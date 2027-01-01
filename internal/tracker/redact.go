package tracker

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	redacted = "[redacted]"

	// Withheld replaces an excerpt the remaining-secret check did not clear.
	Withheld = "excerpt withheld"

	// ShortSecretWarning is reported when a known secret, or a line of one, is too short to mask.
	ShortSecretWarning = "secret shorter than 8 bytes is not masked"

	minSecretBytes  = 8
	maxMessageBytes = 512
	maxLogLines     = 200
	maxLogBytes     = 16 << 10
	maxStderrBytes  = 4 << 10
	// minCutStderrBytes is what must be left of a stderr whose beginning is lost. A secret cut
	// in half there is not recognised, so it has to stay far from the part that is shown.
	minCutStderrBytes = 32 << 10
)

// Paths are the known paths of the machine. Every spelling of a path is listed: the original
// value and the one with symlinks resolved.
type Paths struct {
	Root       []string
	GoModCache []string
	GoPath     []string
	Temp       []string
	Home       []string
}

// Redactor turns free text into excerpts and signatures. It is the only way free text gets into
// a payload. docs/76-issue-tracker-redaction.md owns the contract.
type Redactor struct {
	index    map[uint64][]string
	known    []pathForm
	users    []string
	check    *leakCheck
	warnings []string
	withhold bool

	// The two defence-in-depth layers, switched off only by tests that need the check alone.
	skipMasking      bool
	skipEncodedPaths bool
}

// NewRedactor builds a redactor for the known secret values and paths. incomplete says that some
// secret value could not be read: the check cannot vouch for any text then, so every excerpt is
// withheld.
func NewRedactor(secrets []string, paths Paths, incomplete bool) *Redactor {
	r := &Redactor{index: map[uint64][]string{}, known: pathForms(paths), withhold: incomplete}
	r.users = userNames(paths.Home)
	r.check = newLeakCheck(secrets, paths)
	seen := map[string]bool{}
	for _, secret := range secrets {
		for _, unit := range secretUnits(secret) {
			if len(unit) < minSecretBytes {
				if len(r.warnings) == 0 {
					r.warnings = []string{ShortSecretWarning}
				}
				continue
			}
			for _, needle := range encodedVariants(unit) {
				if len(needle) >= minSecretBytes && !seen[needle] {
					seen[needle] = true
					key := prefixKey(needle)
					r.index[key] = append(r.index[key], needle)
				}
			}
		}
	}
	return r
}

// Warnings returns what the user should know about the redaction. It never names a secret.
func (r *Redactor) Warnings() []string { return slices.Clone(r.warnings) }

// Excerpt is free text that may leave the host, or the notice that replaced it.
type Excerpt struct {
	Text      string
	Truncated bool
	Withheld  bool
}

// MessageExcerpt returns the first line of text, redacted, at most 512 bytes.
func (r *Redactor) MessageExcerpt(text string) Excerpt {
	line, _, _ := strings.Cut(strings.TrimSpace(r.redact(text)), "\n")
	line = withoutMarker(strings.TrimRight(line, " \t"))
	cut := cutBytes(line, maxMessageBytes)
	return r.release(cut, len(cut) < len(line))
}

// LogExcerpt returns the last lines of a run log, redacted, at most 200 lines and 16 KiB. The
// whole log is redacted before it is cut, so a cut inside a secret leaves no part of it.
func (r *Redactor) LogExcerpt(log string, lines int) Excerpt {
	if lines <= 0 {
		return Excerpt{}
	}
	text := strings.Trim(withoutMarker(r.redact(log)), "\n")
	all := strings.Split(text, "\n")
	tail := tailBytes(strings.Join(all[max(0, len(all)-min(lines, maxLogLines)):], "\n"), maxLogBytes)
	return r.release(tail, len(tail) < len(text))
}

// StderrExcerpt returns the end of a child's stderr, redacted, at most 4 KiB. cut says that the
// beginning of stderr was already lost.
func (r *Redactor) StderrExcerpt(stderr string, cut bool) Excerpt {
	text := strings.Trim(r.redact(stderr), "\n")
	if cut && len(text) < minCutStderrBytes {
		return Excerpt{Text: Withheld, Withheld: true}
	}
	tail := tailBytes(text, maxStderrBytes)
	return r.release(tail, cut || len(tail) < len(text))
}

var markerPattern = regexp.MustCompile(`(?i)dva-fingerprint:`)

// withoutMarker breaks a marker in free text. Some trackers find the item of a problem by the
// marker line of its body, and a log that prints one could name another problem.
func withoutMarker(text string) string {
	return markerPattern.ReplaceAllString(text, "dva-fingerprint :")
}

// AllowsKey reports whether a project key can be sent. It is false for a key that holds a known
// secret.
func (r *Redactor) AllowsKey(key string) bool { return r.check.passes(key) }

// release is the fail-closed gate: the exact bytes that would leave are checked, and one finding
// or an unfinished check replaces all of them.
func (r *Redactor) release(text string, truncated bool) Excerpt {
	if text == "" {
		return Excerpt{}
	}
	if r.withhold || !r.check.passes(text) {
		return Excerpt{Text: Withheld, Withheld: true}
	}
	return Excerpt{Text: text, Truncated: truncated}
}

// signature is the fingerprint input for free text. It never leaves the host.
func (r *Redactor) signature(text string) string { return normalize(r.redact(text)) }

// segment is a piece of text. A fixed one is a mask or a placeholder no later step may change.
type segment struct {
	text  string
	fixed bool
}

func (r *Redactor) redact(text string) string {
	segments := r.mask(plainText(text))
	for _, form := range r.known {
		if form.encoded && r.skipEncodedPaths {
			continue
		}
		segments = form.rewrite(segments)
	}
	var out strings.Builder
	for _, s := range segments {
		if s.fixed {
			out.WriteString(s.text)
			continue
		}
		written := out.String()
		out.WriteString(r.rewriteUnknownPaths(s.text, written[max(0, len(written)-4):]))
	}
	return out.String()
}

var terminalSequence = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[@-Z\\^_])`)

// plainText drops terminal sequences, control characters and invisible format characters and
// repairs UTF-8 before anything is searched. A colour code or a zero-width space inside a secret
// would otherwise hide it, and the JSON encoder would change invalid bytes after the check had
// seen them. The Unicode line and paragraph separators become line breaks.
func plainText(text string) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	text = strings.Map(func(c rune) rune {
		if unicode.Is(unicode.Cf, c) {
			return -1
		}
		return c
	}, text)
	text = terminalSequence.ReplaceAllString(text, "")
	text = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n").Replace(text)
	return strings.Map(func(c rune) rune {
		if c != '\n' && c != '\t' && unicode.IsControl(c) {
			return -1
		}
		return c
	}, text)
}

// secretUnits returns the strings to mask for one value: the value and each of its lines.
func secretUnits(value string) []string {
	var units []string
	add := func(unit string) {
		if strings.TrimSpace(unit) != "" && !slices.Contains(units, unit) {
			units = append(units, unit)
		}
	}
	plain := plainText(value)
	if !strings.Contains(strings.TrimSpace(plain), "\n") {
		add(value)
	}
	for line := range strings.SplitSeq(plain, "\n") {
		add(line)
		add(strings.TrimSpace(line))
	}
	// The whole of a multi-line value matters for encodings that hide its line breaks.
	if whole := strings.TrimSpace(value); len(whole) >= minSecretBytes {
		add(value)
		add(whole)
	}
	return units
}

func encodedVariants(value string) []string {
	variants := []string{
		value, quotedBody(value), jsonBody(value, true), jsonBody(value, false),
		url.QueryEscape(value), url.PathEscape(value),
		strings.TrimPrefix(url.UserPassword("", value).String(), ":"),
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
		variants = append(variants, encoding.EncodeToString([]byte(value)),
			encoding.WithPadding(base64.NoPadding).EncodeToString([]byte(value)))
		// Other data before the value moves it by 0, 1 or 2 bytes, and data after it changes the
		// last character. What is left after trimming both ends depends on the value alone.
		for shift, lead := range []int{0, 2, 3} {
			padded := append(make([]byte, shift), value...)
			text := encoding.WithPadding(base64.NoPadding).EncodeToString(padded)
			if len(padded)%3 != 0 {
				text = text[:len(text)-1]
			}
			variants = append(variants, text[min(lead, len(text)):])
		}
	}
	return variants
}

func quotedBody(value string) string {
	quoted := strconv.Quote(value)
	return quoted[1 : len(quoted)-1]
}

func jsonBody(value string, escapeHTML bool) string {
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(escapeHTML)
	if err := encoder.Encode(value); err != nil {
		return value
	}
	text := strings.TrimSuffix(out.String(), "\n")
	return text[1 : len(text)-1]
}

type span struct{ start, end int }

// mask replaces secrets and secret-looking patterns. All of them are located in the original
// text and overlapping spans are joined, so masking one never hides another.
func (r *Redactor) mask(text string) []segment {
	var spans []span
	if !r.skipMasking {
		spans = append(r.secretSpans(text), patternSpans(text)...)
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start < spans[j].start })
	var segments []segment
	done := 0
	for i := 0; i < len(spans); {
		joined := spans[i]
		for i++; i < len(spans) && spans[i].start <= joined.end; i++ {
			joined.end = max(joined.end, spans[i].end)
		}
		segments = append(segments, segment{text: text[done:joined.start]}, segment{redacted, true})
		done = joined.end
	}
	return append(segments, segment{text: text[done:]})
}

func prefixKey(s string) uint64 {
	var key uint64
	for i := range minSecretBytes {
		key = key<<8 | uint64(s[i])
	}
	return key
}

// secretSpans finds every occurrence, overlapping ones included, in one pass: a run log can be
// large and each secret has many variants.
func (r *Redactor) secretSpans(text string) []span {
	var spans []span
	var key uint64
	for i := range len(text) {
		key = key<<8 | uint64(text[i])
		start := i + 1 - minSecretBytes
		if start < 0 {
			continue
		}
		for _, needle := range r.index[key] {
			if strings.HasPrefix(text[start:], needle) {
				spans = append(spans, span{start, start + len(needle)})
			}
		}
	}
	return spans
}

// Each pattern's first group is the part to mask.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/=-]+)`),
	regexp.MustCompile(`(?i)\bauthorization["']?\s*[:=]\s*["']?basic\s+([A-Za-z0-9._~+/=-]+)`),
	// A block without its end is masked to the end of the text.
	regexp.MustCompile(`(-----BEGIN [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----(?s:.*?)(?:-----END [A-Z0-9 ]*PRIVATE KEY[A-Z ]*-----|\z))`),
	regexp.MustCompile(`(?i)(?:password|passwd)["']?\s*=\s*("(?:[^"\\\n]|\\.)*"|'[^'\n]*'|[^\s&;,]+)`),
	regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://([^\s/?#"'<>]+)@`),
}

var (
	urlQueryPattern = regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^\s"'<>?#]*\?([^\s"'<>#]+)`)
	queryPart       = regexp.MustCompile(`[^&]+`)
)

func patternSpans(text string) []span {
	var spans []span
	for _, pattern := range secretPatterns {
		for _, m := range pattern.FindAllStringSubmatchIndex(text, -1) {
			spans = append(spans, span{m[2], m[3]})
		}
	}
	for _, m := range urlQueryPattern.FindAllStringSubmatchIndex(text, -1) {
		for _, part := range queryPart.FindAllStringIndex(text[m[2]:m[3]], -1) {
			start, end := m[2]+part[0], m[2]+part[1]
			if name := strings.IndexByte(text[start:end], '='); name >= 0 {
				start += name + 1
			}
			if start < end {
				spans = append(spans, span{start, end})
			}
		}
	}
	return spans
}

// tailBytes returns at most the last limit bytes of s, from the start of a line if it can.
func tailBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	s = s[len(s)-limit:]
	if _, rest, found := strings.Cut(s, "\n"); found && rest != "" {
		s = rest
	}
	for s != "" && !utf8.RuneStart(s[0]) {
		s = s[1:]
	}
	return s
}

// cutBytes returns at most limit bytes of s without splitting a character.
func cutBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}
