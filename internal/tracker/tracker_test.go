package tracker

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const testSecret = "SYNTHETIC-known-secret"

func testRenderer(options Options) *Renderer {
	options.ProjectKey = "acme-api"
	options.Version = "1.2.3"
	return NewRenderer(options, NewRedactor([]string{testSecret}, Paths{Home: []string{"/home/jdoe"}}, false))
}

func ciProblem() Problem {
	dirty := true
	return Problem{
		Source: SourceCI, Status: "failed", Profile: "full", Step: "unit-test",
		Message: "exit status 2", Log: "one\ntwo",
		Commit: "0123456789abcdef0123456789abcdef01234567", Dirty: &dirty,
		RunID: "0a1b2c3d4e5f", RunURL: "https://github.example/o/r/actions/runs/42",
		OccurredAt: time.Date(2026, 9, 1, 3, 4, 5, 0, time.UTC),
	}
}

func TestRenderCI(t *testing.T) {
	item := testRenderer(Options{Labels: []string{"dva"}, IncludeMessage: true, LogLines: 1}).Render(ciProblem())
	fingerprint := Fingerprint("acme-api", SourceCI, "full", "unit-test", "failed exit status <n>")
	if item.Fingerprint != fingerprint {
		t.Errorf("fingerprint = %s, want %s", item.Fingerprint, fingerprint)
	}
	if want := "[dva] acme-api ci full unit-test: failed"; item.Title != want {
		t.Errorf("title = %q, want %q", item.Title, want)
	}
	if want := []string{"dva", "dva-fp-" + fingerprint}; !slices.Equal(item.Labels, want) {
		t.Errorf("labels = %q, want %q", item.Labels, want)
	}
	occurrence := `occurred at: 2026-09-01T03:04:05Z
run: 0a1b2c3d4e5f
run url: https://github.example/o/r/actions/runs/42
commit: 0123456789abcdef0123456789abcdef01234567
dirty: true
dva version: 1.2.3

message:
` + "```\nexit status 2\n```" + `

run log tail (all steps) (truncated):
` + "```\ntwo\n```"
	body := `project: acme-api
source: ci
scope: full
subject: unit-test
status: failed
exit code: 2
` + occurrence + "\n\ndva-fingerprint: " + fingerprint
	if item.Body != body {
		t.Errorf("body:\n%s\nwant:\n%s", item.Body, body)
	}
	if item.Comment != occurrence {
		t.Errorf("comment:\n%s\nwant:\n%s", item.Comment, occurrence)
	}
}

var fieldLine = regexp.MustCompile(`^(project|source|scope|subject|status|exit code|occurred at|run|run url|commit|dirty|dva version|previous item|dva-fingerprint): `)

// With both excerpts closed, free text reaches the payload only as a hash.
func TestPayloadIsAllowlisted(t *testing.T) {
	free := "leak " + testSecret + " LEAKED-WORD"
	ci := ciProblem()
	ci.Message, ci.Log = free, free
	for name, problem := range map[string]Problem{
		"ci":       ci,
		"validate": {Source: SourceValidate, Status: "error", Category: "semantic", Message: free},
		"doctor":   {Source: SourceDoctor, Status: "failed", Check: "docker daemon", Message: free},
	} {
		t.Run(name, func(t *testing.T) {
			item := testRenderer(Options{}).Render(problem).WithPrevious("https://tracker.example/items/7")
			for line := range strings.SplitSeq(item.Body+"\n"+item.Comment, "\n") {
				if line != "" && !fieldLine.MatchString(line) {
					t.Errorf("line is not an allowed field: %q", line)
				}
			}
			for _, operation := range []Operation{OperationFind, OperationCreate, OperationComment, OperationReopen, OperationStatus} {
				data, err := json.Marshal(item.Request(operation, "7"))
				if err != nil {
					t.Fatal(err)
				}
				for _, word := range []string{testSecret, "leak", "LEAKED-WORD"} {
					if strings.Contains(string(data), word) {
						t.Errorf("%s: free text in the request: %s", operation, data)
					}
				}
				var fields map[string]any
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				want := []string{
					"body", "fingerprint", "id", "idempotency_key", "label", "labels",
					"operation", "project_key", "protocol", "title",
				}
				if got := slices.Sorted(maps.Keys(fields)); !slices.Equal(got, want) {
					t.Errorf("%s: keys = %q", operation, got)
				}
			}
		})
	}
}

func TestRequestFieldsByOperation(t *testing.T) {
	item := testRenderer(Options{}).Render(ciProblem())
	create := item.Request(OperationCreate, "")
	if create.ID != nil || *create.IdempotencyKey != item.Fingerprint+":0" || *create.Title != item.Title ||
		*create.Body != item.Body || !slices.Contains(create.Labels, item.Label) {
		t.Errorf("create = %+v", create)
	}
	comment := item.Request(OperationComment, "7")
	if *comment.ID != "7" || *comment.Body != item.Comment || comment.Title != nil || comment.IdempotencyKey != nil {
		t.Errorf("comment = %+v", comment)
	}
	find := item.Request(OperationFind, "7")
	if find.ID != nil || find.Body != nil || find.Label != item.Label || find.Protocol != Protocol {
		t.Errorf("find = %+v", find)
	}
}

func TestWithheldExcerptLeavesNoLine(t *testing.T) {
	renderer := testRenderer(Options{IncludeMessage: true, LogLines: 50})
	renderer.redactor.skipMasking = true
	problem := ciProblem()
	problem.Message = "first " + testSecret
	problem.Log = "KEEP-OUT one\n" + testSecret + "\nKEEP-OUT two"
	item := renderer.Render(problem)
	for _, text := range []string{item.Title, item.Body, item.Comment} {
		if strings.Contains(text, testSecret) || strings.Contains(text, "KEEP-OUT") || strings.Contains(text, "first") {
			t.Errorf("withheld text leaked: %s", text)
		}
	}
	if strings.Count(item.Body, Withheld) != 2 {
		t.Errorf("body:\n%s", item.Body)
	}
}

// The messages of dva validate and dva doctor go through the same gate as those of CI.
func TestCheckSourcesWithholdAMissedSecret(t *testing.T) {
	renderer := testRenderer(Options{IncludeMessage: true})
	renderer.redactor.skipMasking = true
	for name, problem := range map[string]Problem{
		"validate": {Source: SourceValidate, Status: "error", Category: "semantic", Message: "first " + testSecret},
		"doctor":   {Source: SourceDoctor, Status: "failed", Check: "docker daemon", Message: "first " + testSecret},
	} {
		t.Run(name, func(t *testing.T) {
			item := renderer.Render(problem)
			for _, text := range []string{item.Title, item.Body, item.Comment} {
				if strings.Contains(text, testSecret) || strings.Contains(text, "first") {
					t.Errorf("withheld text leaked: %s", text)
				}
			}
			if strings.Count(item.Body, Withheld) != 1 {
				t.Errorf("body:\n%s", item.Body)
			}
		})
	}
}

func TestFieldFormats(t *testing.T) {
	render := testRenderer(Options{}).Render
	for name, c := range map[string]struct {
		problem        Problem
		scope, subject string
		status         string
	}{
		"profile":            {Problem{Source: SourceCI, Status: "timed_out", Profile: "full"}, "full", "(profile)", "timed_out"},
		"subproject":         {Problem{Source: SourceCI, Status: "failed", Profile: "full", Subproject: "web", Step: "a"}, "full@web", "a", "failed"},
		"bad names":          {Problem{Source: SourceCI, Status: "canceled", Profile: "a b", Step: "x\ny"}, "", "", ""},
		"secret in names":    {Problem{Source: SourceCI, Status: "failed", Profile: testSecret, Step: testSecret}, "", "", "failed"},
		"schema path":        {Problem{Source: SourceValidate, Status: "error", SchemaPath: "services.0.name"}, "-", "schema:services.0.name", "error"},
		"schema root":        {Problem{Source: SourceValidate, Status: "error", SchemaPath: "(root)"}, "-", "schema:(root)", "error"},
		"schema other":       {Problem{Source: SourceValidate, Status: "error", SchemaPath: "a b/c"}, "-", "schema:(other)", "error"},
		"schema long":        {Problem{Source: SourceValidate, Status: "error", SchemaPath: strings.Repeat("a", 201)}, "-", "schema:(other)", "error"},
		"secret schema path": {Problem{Source: SourceValidate, Status: "error", SchemaPath: "env." + testSecret}, "-", "", "error"},
		"category":           {Problem{Source: SourceValidate, Status: "warning", Category: "compose_name"}, "-", "compose_name", "warning"},
		"no category":        {Problem{Source: SourceValidate, Status: "error"}, "-", "config", "error"},
		"doctor":             {Problem{Source: SourceDoctor, Status: "failed", Check: "docker daemon"}, "-", "docker daemon", "failed"},
		"doctor two lines":   {Problem{Source: SourceDoctor, Status: "failed", Check: "a\nb"}, "-", "", "failed"},
		"doctor secret":      {Problem{Source: SourceDoctor, Status: "failed", Check: "key " + testSecret}, "-", "", "failed"},
	} {
		item := render(c.problem)
		if item.Scope != c.scope || item.Subject != c.subject || item.Status != c.status {
			t.Errorf("%s: got %q %q %q", name, item.Scope, item.Subject, item.Status)
		}
	}
}

func TestOccurrenceFormats(t *testing.T) {
	problem := ciProblem()
	problem.Commit, problem.RunID = "HEAD", "../run"
	problem.Message = "step: exit status 2"
	for _, link := range []string{
		"http://ci.example/1", "https://u:p@ci.example/1", "https://ci.example/1?t=x",
		"https://ci.example/1#x", "https://ci.example/a b", "ftp://ci.example/1", "/1",
	} {
		problem.RunURL = link
		item := testRenderer(Options{}).Render(problem)
		if want := "occurred at: 2026-09-01T03:04:05Z\ndva version: 1.2.3"; item.Comment != want {
			t.Errorf("%s: comment = %q", link, item.Comment)
		}
		if item.ExitCode != nil {
			t.Errorf("exit code = %d", *item.ExitCode)
		}
	}
	problem.RunURL = "http://ci.example/1"
	if item := testRenderer(Options{PlainHTTPRunURL: true}).Render(problem); !strings.Contains(item.Comment, problem.RunURL) {
		t.Errorf("plain http run URL missing: %q", item.Comment)
	}
}

func TestWithPrevious(t *testing.T) {
	item := testRenderer(Options{}).Render(ciProblem())
	linked := item.WithPrevious("http://tracker.example/7?x=1")
	if !strings.HasSuffix(linked.Body, "\nprevious item: http://tracker.example/7?x=1\n"+Marker(item.Fingerprint)) {
		t.Errorf("body:\n%s", linked.Body)
	}
	for _, link := range []string{"", "https://u@tracker.example/7", "javascript:x", "https://t.example/a\nb", "https://t.example/" + strings.Repeat("a", 2048)} {
		if got := item.WithPrevious(link); got.Body != item.Body {
			t.Errorf("%q was linked", link)
		}
	}
}

func TestSizeLimits(t *testing.T) {
	problem := ciProblem()
	problem.Profile, problem.Step = strings.Repeat("p", 100), strings.Repeat("s", 100)
	problem.Log = strings.Repeat("`", maxLogBytes)
	item := testRenderer(Options{IncludeMessage: true, LogLines: 200}).Render(problem)
	if n := len([]rune(item.Title)); n != maxTitleRunes || !strings.HasSuffix(item.Title, "…") {
		t.Errorf("title has %d characters: %q", n, item.Title)
	}
	item = item.WithPrevious("https://t.example/" + strings.Repeat("a", 2000))
	if len(item.Body) > maxBodyBytes || !strings.HasSuffix(item.Body, "\n"+Marker(item.Fingerprint)) {
		t.Errorf("body has %d bytes", len(item.Body))
	}
}

// machine is one simulated host: where things are and what its secret is.
type machine struct {
	paths  Paths
	secret string
}

func (m machine) redactor() *Redactor { return NewRedactor([]string{m.secret}, m.paths, false) }

func machines() []machine {
	return []machine{
		{Paths{
			Root: []string{"/work/acme/api"}, GoModCache: []string{"/home/jdoe/go/pkg/mod"}, GoPath: []string{"/home/jdoe/go"},
			Temp: []string{"/tmp"}, Home: []string{"/home/jdoe"},
		}, "SYNTHETIC-first-machine"},
		{Paths{
			Root: []string{"/Users/msmith/src/api"}, GoModCache: []string{"/Volumes/cache/mod"}, GoPath: []string{"/Users/msmith/go"},
			Temp: []string{"/var/folders/xy/T", "/private/var/folders/xy/T"}, Home: []string{"/Users/msmith"},
		}, `SYNTH"second\machine`},
	}
}

func (m machine) failure(temp, number, id string) string {
	return "open " + m.paths.Root[0] + "/cmd/main.go: read " + m.paths.GoModCache[0] + "/a.example/b@v1/c.go: " +
		temp + "/work/x.sock and " + m.paths.Home[0] + "/.netrc with " + quotedBody(m.secret) +
		" failed after " + number + " tries (" + id + ")"
}

func TestTwoMachinesRenderTheSame(t *testing.T) {
	var items []Item
	for _, m := range machines() {
		problem := ciProblem()
		problem.Message = m.failure(m.paths.Temp[len(m.paths.Temp)-1], "3", "deadbeef01")
		problem.Log = problem.Message + "\nlast line"
		renderer := NewRenderer(Options{ProjectKey: "acme-api", IncludeMessage: true, LogLines: 10}, m.redactor())
		items = append(items, renderer.Render(problem))
	}
	if items[0].Body != items[1].Body || items[0].Title != items[1].Title || items[0].Comment != items[1].Comment ||
		items[0].Fingerprint != items[1].Fingerprint {
		t.Errorf("first:\n%s\nsecond:\n%s", items[0].Body, items[1].Body)
	}
	want := "open cmd/main.go: read <gomodcache>/a.example/b@v1/c.go: <tmp>/work/x.sock and <home>/.netrc with [redacted] failed after 3 tries (deadbeef01)"
	if !strings.Contains(items[0].Body, "\n"+want+"\n") {
		t.Errorf("body:\n%s\nwant line:\n%s", items[0].Body, want)
	}
}

func TestSignatureIsStable(t *testing.T) {
	want := "open cmd/main.go: read <gomodcache>/a.example/b@v<n>/c.go: <tmp>/work/x.sock and <home>/.netrc with [redacted] failed after <n> tries (<hex>)"
	for _, m := range machines() {
		for _, temp := range m.paths.Temp {
			for _, varying := range [][2]string{{"3", "deadbeef01"}, {"117", "0123456789abcdef"}} {
				if got := m.redactor().signature(m.failure(temp, varying[0], varying[1])); got != want {
					t.Errorf("got  %s\nwant %s", got, want)
				}
			}
		}
	}
}

func TestNormalize(t *testing.T) {
	for input, want := range map[string]string{
		"  a \t\n b  ":          "a b",
		"port 5432, id 1234567": "port <n>, id <hex>",
		"cafe 12ab":             "cafe <n>ab",
	} {
		if got := normalize(input); got != want {
			t.Errorf("normalize(%q) = %q, want %q", input, got, want)
		}
	}
	if got := normalize(strings.Repeat("é", 400)); len(got) != maxMessageBytes {
		t.Errorf("signature has %d bytes", len(got))
	}
}

func TestFingerprintFormat(t *testing.T) {
	fingerprint := Fingerprint("k", SourceDoctor, "-", "docker", "x")
	if !regexp.MustCompile(`^v1-[0-9a-f]{24}$`).MatchString(fingerprint) {
		t.Errorf("fingerprint = %q", fingerprint)
	}
	if !labelFormat.MatchString(Label(fingerprint)) {
		t.Errorf("label = %q", Label(fingerprint))
	}
	if fingerprint == Fingerprint("k", SourceDoctor, "-", "dockerx", "") {
		t.Error("the fields run into each other")
	}
}

func TestIncompleteSecretsWithholdNames(t *testing.T) {
	options := Options{ProjectKey: "acme-api", Labels: []string{"dva"}}
	complete := NewRenderer(options, NewRedactor([]string{testSecret}, Paths{}, false))
	incomplete := NewRenderer(options, NewRedactor([]string{testSecret}, Paths{}, true))
	for name, c := range map[string]struct {
		problem        Problem
		scope, subject string
	}{
		"ci":         {ciProblem(), "", ""},
		"ci profile": {Problem{Source: SourceCI, Status: "timed_out", Profile: "full"}, "", "(profile)"},
		"schema":     {Problem{Source: SourceValidate, Status: "error", SchemaPath: "services.0"}, "-", ""},
		"category":   {Problem{Source: SourceValidate, Status: "error", Category: "compose_name"}, "-", "compose_name"},
		"config":     {Problem{Source: SourceValidate, Status: "error"}, "-", "config"},
		"doctor":     {Problem{Source: SourceDoctor, Status: "failed", Check: "docker daemon"}, "-", ""},
	} {
		item := incomplete.Render(c.problem)
		if item.Scope != c.scope || item.Subject != c.subject {
			t.Errorf("%s: got %q %q", name, item.Scope, item.Subject)
		}
		if want := complete.Render(c.problem).Fingerprint; item.Fingerprint != want {
			t.Errorf("%s: fingerprint = %s, want %s", name, item.Fingerprint, want)
		}
		if item.ProjectKey != "acme-api" || !slices.Contains(item.Labels, "dva") {
			t.Errorf("%s: key = %q, labels = %q", name, item.ProjectKey, item.Labels)
		}
	}
}

func TestHiddenNamesStayDistinct(t *testing.T) {
	render := testRenderer(Options{}).Render
	seen := map[string]string{}
	for _, check := range []string{"key " + testSecret, "token " + testSecret, "a\nb", "a\nc"} {
		item := render(Problem{Source: SourceDoctor, Status: "failed", Check: check})
		if item.Subject != "" {
			t.Errorf("subject = %q", item.Subject)
		}
		if other, ok := seen[item.Fingerprint]; ok {
			t.Errorf("%q and %q share a fingerprint", check, other)
		}
		seen[item.Fingerprint] = check
	}
}

func TestKeyAndLabelsAreChecked(t *testing.T) {
	const secret = "synthetic-known-secret"
	redactor := NewRedactor([]string{secret}, Paths{}, false)
	problem := ciProblem()
	problem.Labels = []string{"team-" + secret, "ops"}
	item := NewRenderer(Options{ProjectKey: secret, Labels: []string{secret, "dva"}}, redactor).Render(problem)
	if want := []string{"dva", "ops", item.Label}; item.ProjectKey != "" || !slices.Equal(item.Labels, want) {
		t.Errorf("key = %q, labels = %q", item.ProjectKey, item.Labels)
	}
	if strings.Contains(item.Body+item.Title, secret) {
		t.Errorf("the secret is in the item")
	}
	if redactor.AllowsKey(secret) || !redactor.AllowsKey("acme-api") {
		t.Error("AllowsKey is wrong")
	}
}

func TestExcerptCannotHoldAMarker(t *testing.T) {
	problem := ciProblem()
	problem.Message = "DVA-fingerprint: v1-planted"
	problem.Log = "x\ndva-fingerprint: v1-planted\ndva-\u200bfingerprint: v1-planted\u2028dva-fingerprint: v1-planted"
	item := testRenderer(Options{IncludeMessage: true, LogLines: 10}).Render(problem)
	if n := strings.Count(strings.ToLower(item.Body), "dva-fingerprint:"); n != 1 || !strings.HasSuffix(item.Body, Marker(item.Fingerprint)) {
		t.Errorf("%d markers in:\n%s", n, item.Body)
	}
}
