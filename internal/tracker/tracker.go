// Package tracker renders a failure DVA found as an issue-tracker item: title, body, labels,
// comment and the stable fingerprint that identifies it.
//
// What may leave the host is an allowlist of format-checked fields plus redacted excerpts that
// fail closed (docs/76-issue-tracker-redaction.md). The package reads no configuration:
// callers map their results to a Problem.
//
// Send reports items through an Adapter (docs/76-issue-tracker-adapters.md).
package tracker

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Protocol is the version of the request document.
const Protocol = "dva.tracker/v1"

// Source is the command that found a problem.
type Source string

const (
	SourceCI       Source = "ci"
	SourceValidate Source = "validate"
	SourceDoctor   Source = "doctor"
)

// Problem holds the raw facts of one failure. Rendering checks every field, so a caller passes
// what it has. A field that breaks its format is left empty.
type Problem struct {
	Source Source
	Status string

	// ci. An empty Step means the profile itself failed, by its deadline.
	Profile    string
	Subproject string
	Step       string

	// validate. A problem with neither is reported under the subject "config".
	Category   string
	SchemaPath string

	// doctor
	Check string

	// Message is the step error, the validation message or the finding. Log is the run log.
	// Both are free text: they reach a payload only as excerpts.
	Message string
	Log     string

	Commit     string
	Dirty      *bool
	RunID      string
	RunURL     string
	OccurredAt time.Time
	Labels     []string
}

// Options are the settings shared by every problem of one report.
type Options struct {
	ProjectKey string
	Version    string
	Labels     []string
	// IncludeMessage and LogLines open the two excerpts. Both are closed by default.
	IncludeMessage bool
	LogLines       int
	// PlainHTTPRunURL accepts an http run URL, for a CI server that is itself plain http.
	PlainHTTPRunURL bool
}

// Item is a rendered problem. Every string in it may leave the host.
type Item struct {
	ProjectKey  string
	Source      Source
	Scope       string
	Subject     string
	Status      string
	ExitCode    *int
	Fingerprint string
	Label       string
	Labels      []string
	Title       string
	Body        string
	Comment     string
}

// IdempotencyKey identifies one create attempt, made when closedIDs were the only items found.
// It changes once the previous item is closed, so a recurrence is never bound to that item.
func (i Item) IdempotencyKey(closedIDs ...string) string {
	if len(closedIDs) == 0 {
		return i.Fingerprint + ":0"
	}
	sum := sha256.Sum256([]byte(strings.Join(slices.Sorted(slices.Values(closedIDs)), "\n")))
	return i.Fingerprint + ":" + hex.EncodeToString(sum[:])[:12]
}

var (
	hexRun     = regexp.MustCompile(`[0-9A-Fa-f]{7,}`)
	decimalRun = regexp.MustCompile(`[0-9]+`)
	blankRun   = regexp.MustCompile(`\s+`)
)

// normalize removes what differs between two occurrences of one failure. It runs last, on text
// already redacted: a masked value turned into <n> first could no longer be found.
func normalize(text string) string {
	text = hexRun.ReplaceAllString(text, "<hex>")
	text = decimalRun.ReplaceAllString(text, "<n>")
	text = strings.TrimSpace(blankRun.ReplaceAllString(text, " "))
	return cutBytes(text, maxMessageBytes)
}

// Fingerprint identifies a failure across machines. The arguments are the field values, masked
// where they cannot be shown, and the normalised signature.
func Fingerprint(projectKey string, source Source, scope, subject, signature string) string {
	sum := sha256.Sum256([]byte(strings.Join(
		[]string{"v1", projectKey, string(source), scope, subject, signature}, "\x00")))
	return "v1-" + hex.EncodeToString(sum[:])[:24]
}

// Marker is the last line of an item body.
func Marker(fingerprint string) string { return "dva-fingerprint: " + fingerprint }

// Label is the label an item is found by.
func Label(fingerprint string) string { return "dva-fp-" + fingerprint }

const (
	maxTitleRunes = 120
	maxBodyBytes  = 32 << 10
)

// Renderer renders problems with one set of options and one redactor.
type Renderer struct {
	options  Options
	redactor *Redactor
}

func NewRenderer(options Options, redactor *Redactor) *Renderer {
	return &Renderer{options: options, redactor: redactor}
}

// Render turns a problem into an item.
func (r *Renderer) Render(p Problem) Item {
	item := Item{
		ProjectKey: r.cleared(matching(projectKeyFormat, r.options.ProjectKey)),
		Source:     p.Source,
		Scope:      r.name(scopeOf(p), p.Source != SourceCI),
		Subject:    r.name(subjectOf(p), ownSubject(p)),
		Status:     statusOf(p),
		ExitCode:   exitCodeOf(p),
	}
	item.Fingerprint = Fingerprint(item.ProjectKey, item.Source,
		r.identity(scopeOf(p), rawScope(p)), r.identity(subjectOf(p), rawSubject(p)), r.signature(p, item.Status))
	item.Label = Label(item.Fingerprint)
	for _, label := range slices.Concat(r.options.Labels, p.Labels, []string{item.Label}) {
		allowed := label == item.Label || labelFormat.MatchString(label) && r.redactor.check.passes(label)
		if allowed && !slices.Contains(item.Labels, label) {
			item.Labels = append(item.Labels, label)
		}
	}
	item.Title = titleOf(item)

	occurrence := r.occurrence(p)
	head := []string{
		"project: " + item.ProjectKey,
		"source: " + string(item.Source),
		"scope: " + item.Scope,
		"subject: " + item.Subject,
		"status: " + item.Status,
	}
	if item.ExitCode != nil {
		head = append(head, "exit code: "+strconv.Itoa(*item.ExitCode))
	}
	excerpts := r.excerpts(p)
	body := func() string {
		return strings.Join(slices.Concat(head, occurrence, excerpts, []string{"", Marker(item.Fingerprint)}), "\n")
	}
	if item.Body = body(); len(item.Body) > maxBodyBytes-maxURLBytes-64 {
		// Only a fence longer than the excerpt's own backticks gets here. The room left is for
		// the link of WithPrevious.
		excerpts = []string{"", "excerpts omitted: body limit"}
		item.Body = body()
	}
	item.Comment = strings.Join(slices.Concat(occurrence, excerpts), "\n")
	return item
}

// name returns a field as it may leave the host. With an incomplete list of secrets the check
// cannot vouch for a name from the configuration, so only DVA's own words are shown.
func (r *Renderer) name(field string, own bool) string {
	if r.redactor.withhold && !own {
		return ""
	}
	return r.cleared(field)
}

// identity returns the fingerprint input for a name. It is the field itself when nothing known
// is in it, so an incomplete list of secrets does not change the fingerprint. A name that cannot
// be shown counts with its secrets masked, which keeps two such names apart.
func (r *Renderer) identity(field, raw string) string {
	if raw == "" || field != "" && r.redactor.check.passes(field) {
		return field
	}
	return "hidden:" + r.redactor.redact(raw)
}

// cleared empties a well-formed value that holds a known secret or path.
func (r *Renderer) cleared(field string) string {
	if !r.redactor.check.passes(field) {
		return ""
	}
	return field
}

func (r *Renderer) signature(p Problem, status string) string {
	switch p.Source {
	case SourceCI:
		return status + " " + r.redactor.signature(p.Message)
	case SourceValidate:
		line, _, _ := strings.Cut(strings.TrimSpace(r.redactor.redact(p.Message)), "\n")
		return normalize(line)
	default:
		return r.redactor.signature(p.Message)
	}
}

func titleOf(item Item) string {
	title := fmt.Sprintf("[dva] %s %s %s %s: %s", item.ProjectKey, item.Source, item.Scope, item.Subject, item.Status)
	if utf8.RuneCountInString(title) <= maxTitleRunes {
		return title
	}
	return string([]rune(title)[:maxTitleRunes-1]) + "…"
}

// occurrence lists the fields that differ between two occurrences of one item.
func (r *Renderer) occurrence(p Problem) []string {
	var lines []string
	add := func(name, value string) {
		if value != "" {
			lines = append(lines, name+": "+value)
		}
	}
	if !p.OccurredAt.IsZero() {
		add("occurred at", p.OccurredAt.UTC().Format(time.RFC3339))
	}
	add("run", matching(runIDFormat, p.RunID))
	add("run url", runURL(p.RunURL, r.options.PlainHTTPRunURL))
	if commit := matching(commitFormat, p.Commit); commit != "" {
		add("commit", commit)
		if p.Dirty != nil {
			add("dirty", strconv.FormatBool(*p.Dirty))
		}
	}
	add("dva version", matching(versionFormat, r.options.Version))
	return lines
}

// excerpts renders the two opt-in blocks.
func (r *Renderer) excerpts(p Problem) []string {
	var lines []string
	add := func(name string, e Excerpt) {
		if e.Text == "" {
			return
		}
		if e.Truncated {
			name += " (truncated)"
		}
		fence := "```"
		for strings.Contains(e.Text, fence) {
			fence += "`"
		}
		lines = append(lines, "", name+":", fence, e.Text, fence)
	}
	if r.options.IncludeMessage {
		add("message", r.redactor.MessageExcerpt(p.Message))
	}
	if p.Source == SourceCI {
		add("run log tail (all steps)", r.redactor.LogExcerpt(p.Log, r.options.LogLines))
	}
	return lines
}

// Operation is a tracker operation.
type Operation string

const (
	OperationCheck   Operation = "check"
	OperationFind    Operation = "find"
	OperationCreate  Operation = "create"
	OperationComment Operation = "comment"
	OperationReopen  Operation = "reopen"
	OperationStatus  Operation = "status"
)

// Request is the document of docs/76-issue-tracker-adapters.md. A field the operation does not
// use is null.
type Request struct {
	Protocol       string    `json:"protocol"`
	Operation      Operation `json:"operation"`
	ProjectKey     string    `json:"project_key"`
	Fingerprint    string    `json:"fingerprint"`
	Label          string    `json:"label"`
	IdempotencyKey *string   `json:"idempotency_key"`
	ID             *string   `json:"id"`
	Labels         []string  `json:"labels"`
	Title          *string   `json:"title"`
	Body           *string   `json:"body"`

	// CreatedID is set on the find that confirms a create. An adapter whose search is complete
	// only for named items (Jira reconcileIssues) passes it on. It is not part of the document.
	CreatedID string `json:"-"`
}

// Request builds the document for an operation. id names an existing item: check, find and
// create take none.
func (i Item) Request(operation Operation, id string) Request {
	request := Request{
		Protocol: Protocol, Operation: operation,
		ProjectKey: i.ProjectKey, Fingerprint: i.Fingerprint, Label: i.Label,
	}
	switch operation {
	case OperationCheck, OperationFind:
	case OperationCreate:
		key := i.IdempotencyKey()
		request.IdempotencyKey, request.Labels = &key, i.Labels
		request.Title, request.Body = &i.Title, &i.Body
	case OperationComment:
		request.ID, request.Body = &id, &i.Comment
	default:
		request.ID = &id
	}
	return request
}

// WithPrevious returns the item with a link to the closed item it follows, for on_closed: new.
// A URL outside the documented format adds nothing.
func (i Item) WithPrevious(link string) Item {
	if link = previousURL(link); link != "" {
		marker := Marker(i.Fingerprint)
		i.Body = strings.TrimSuffix(i.Body, marker) + "previous item: " + link + "\n" + marker
	}
	return i
}
