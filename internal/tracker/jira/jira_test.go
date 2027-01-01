package jira

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/tracker"
)

const (
	testToken = "test-token-0123456789"
	testEmail = "bot@example.com"
	testLabel = "dva-fp-0123"
)

// fake answers by "METHOD path" and records calls, queries and request bodies. Several answers
// to one call are given in turn, the last one again.
type fake struct {
	answers map[string][]string
	status  map[string]int
	calls   []string
	queries map[string][]string
	bodies  map[string][]map[string]any
}

func newFake(t *testing.T, cloud bool, configure ...func(*Options)) (*fake, tracker.Adapter) {
	t.Helper()
	f := &fake{
		answers: map[string][]string{}, status: map[string]int{},
		queries: map[string][]string{}, bodies: map[string][]map[string]any{},
	}
	authorization := "Bearer " + testToken
	if cloud {
		authorization = "Basic " + base64.StdEncoding.EncodeToString([]byte(testEmail+":"+testToken))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := r.Method + " " + r.URL.Path
		f.calls = append(f.calls, call)
		f.queries[call] = append(f.queries[call], r.URL.RawQuery)
		data, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != authorization || strings.Contains(r.URL.String()+string(data), testToken) {
			t.Errorf("%s: the token is not only in the Authorization header", call)
		}
		if len(data) > 0 {
			body := map[string]any{}
			if err := json.Unmarshal(data, &body); err != nil {
				t.Errorf("%s: %v", call, err)
			}
			f.bodies[call] = append(f.bodies[call], body)
		}
		answers := f.answers[call]
		status := f.status[call]
		if len(answers) == 0 {
			if status == 0 {
				status = http.StatusNotFound
			}
			w.WriteHeader(status)
			return
		}
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(answers[0]))
		if len(answers) > 1 {
			f.answers[call] = answers[1:]
		}
	}))
	t.Cleanup(server.Close)
	options := Options{
		BaseURL: server.URL, Cloud: cloud, Project: "OPS", IssueType: "Bug",
		TokenEnv: "X_TOKEN", EmailEnv: "X_EMAIL", ReopenTransition: "Reopen",
		LookupEnv: lookup(map[string]string{"X_TOKEN": testToken, "X_EMAIL": testEmail}),
	}
	for _, change := range configure {
		change(&options)
	}
	adapter, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	return f, adapter
}

func lookup(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		value, ok := values[name]
		return value, ok
	}
}

func request(id string) tracker.Request {
	title, body := "title", "subject: x\n\ndva-fingerprint: 0123"
	r := tracker.Request{Fingerprint: "0123", Label: testLabel, Labels: []string{"dva", testLabel}, Title: &title, Body: &body}
	if id != "" {
		r.ID = &id
	}
	return r
}

func kindOf(err error) tracker.ErrorKind {
	if failure, ok := errors.AsType[*tracker.Error](err); ok {
		return failure.Kind
	}
	return ""
}

// wikiIssue and adfIssue are search results whose body ends with the marker.
func wikiIssue(id, category string) string {
	return `{"id":"` + id + `","key":"OPS-` + id + `","fields":{"description":"x\r\ndva-fingerprint: 0123",
"labels":["` + testLabel + `"],"created":"2026-12-01T09:00:00.000+0900","status":{"statusCategory":{"key":"` + category + `"}}}}`
}

func adfIssue(id, category string) string {
	// An edit split the marker into two text nodes.
	return `{"id":"` + id + `","key":"OPS-` + id + `","fields":{"description":{"type":"doc","version":1,"content":[
{"type":"bulletList","content":[{"type":"listItem","content":[{"type":"paragraph","content":[{"type":"text","text":"x"}]}]}]},
{"type":"paragraph","content":[{"type":"text","text":"dva-finger"},{"type":"text","text":"print: 0123"}]}]},
"labels":["` + testLabel + `"],"status":{"statusCategory":{"key":"` + category + `"}}}}`
}

func TestNeedsCredentials(t *testing.T) {
	for name, values := range map[string]map[string]string{
		"no token":      {"X_EMAIL": testEmail},
		"bad token":     {"X_TOKEN": testToken + "\n", "X_EMAIL": testEmail},
		"no email":      {"X_TOKEN": testToken},
		"colon in name": {"X_TOKEN": testToken, "X_EMAIL": testEmail + ":x"},
	} {
		_, err := New(Options{
			BaseURL: "https://jira.example.com", Cloud: true, TokenEnv: "X_TOKEN", EmailEnv: "X_EMAIL",
			LookupEnv: lookup(values),
		})
		if kindOf(err) != tracker.KindAuth || strings.Contains(err.Error(), testToken) || strings.Contains(err.Error(), testEmail) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestCloudFindPagesAndReconciles(t *testing.T) {
	f, adapter := newFake(t, true)
	const call = "POST /rest/api/3/search/jql"
	f.answers[call] = []string{
		`{"issues":[` + adfIssue("10", "indeterminate") + `],"nextPageToken":"p2"}`,
		`{"issues":[` + adfIssue("11", "done") + `]}`,
	}
	r := request("")
	r.CreatedID = "11"
	items, err := adapter.Find(t.Context(), r)
	if err != nil || len(items) != 2 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	if items[0].State != tracker.StateOpen || items[0].Fingerprint != "0123" || !strings.HasSuffix(items[0].URL, "/browse/OPS-10") ||
		items[1].State != tracker.StateClosed {
		t.Errorf("items = %+v", items)
	}
	bodies := f.bodies[call]
	if len(bodies) != 2 || bodies[0]["jql"] != `project = "OPS" AND labels = "`+testLabel+`"` ||
		bodies[0]["nextPageToken"] != nil || bodies[1]["nextPageToken"] != "p2" {
		t.Fatalf("bodies = %v", bodies)
	}
	for _, body := range bodies {
		if ids, ok := body["reconcileIssues"].([]any); !ok || len(ids) != 1 || ids[0] != float64(11) {
			t.Errorf("reconcileIssues = %v", body["reconcileIssues"])
		}
	}
}

func TestCloudFindStopsAtARepeatedToken(t *testing.T) {
	f, adapter := newFake(t, true)
	f.answers["POST /rest/api/3/search/jql"] = []string{`{"issues":[],"nextPageToken":"again"}`}
	if _, err := adapter.Find(t.Context(), request("")); kindOf(err) != tracker.KindProtocol || len(f.calls) != 2 {
		t.Errorf("error = %v after %d calls", err, len(f.calls))
	}
}

func TestDataCenterFindPages(t *testing.T) {
	f, adapter := newFake(t, false)
	const call = "GET /rest/api/2/search"
	f.answers[call] = []string{
		`{"total":2,"issues":[` + wikiIssue("10", "new") + `]}`,
		`{"total":2,"issues":[` + wikiIssue("11", "done") + `]}`,
	}
	items, err := adapter.Find(t.Context(), request(""))
	if err != nil || len(items) != 2 || items[0].State != tracker.StateOpen || items[1].State != tracker.StateClosed ||
		items[0].Fingerprint != "0123" || items[0].CreatedAt.IsZero() {
		t.Fatalf("items = %+v, %v", items, err)
	}
	queries := f.queries[call]
	if len(queries) != 2 || !strings.Contains(queries[0], "startAt=0") || !strings.Contains(queries[1], "startAt=1") ||
		!strings.Contains(queries[0], "labels+%3D+%22"+testLabel+"%22") {
		t.Errorf("queries = %v", queries)
	}
}

func TestDataCenterFindNeedsEveryPage(t *testing.T) {
	f, adapter := newFake(t, false)
	f.answers["GET /rest/api/2/search"] = []string{`{"total":3,"issues":[]}`}
	if _, err := adapter.Find(t.Context(), request("")); kindOf(err) != tracker.KindProtocol {
		t.Errorf("error = %v", err)
	}
}

func TestCloudCreateSendsADF(t *testing.T) {
	f, adapter := newFake(t, true)
	const call = "POST /rest/api/3/issue"
	f.answers[call] = []string{`{"id":"10","key":"OPS-10"}`}
	r := request("")
	body := "project: p\nsubject: x\n\nmessage:\n```\nboom\n\nend\n```\n\ndva-fingerprint: 0123"
	r.Body = &body
	item, err := adapter.Create(t.Context(), r)
	if err != nil || item.ID != "10" || item.Fingerprint != "0123" || !strings.HasSuffix(item.URL, "/browse/OPS-10") {
		t.Fatalf("item = %+v, %v", item, err)
	}
	sent, err := json.Marshal(f.bodies[call][0]["fields"].(map[string]any)["description"])
	if err != nil {
		t.Fatal(err)
	}
	var doc node
	if err := json.Unmarshal(sent, &doc); err != nil {
		t.Fatal(err)
	}
	var types []string
	for _, child := range doc.Content {
		types = append(types, child.Type)
	}
	if !slices.Equal(types, []string{"paragraph", "paragraph", "codeBlock", "paragraph"}) ||
		doc.Content[2].lines() != "boom\n\nend" || doc.Content[3].lines() != "dva-fingerprint: 0123" {
		t.Errorf("description = %s", sent)
	}
}

func TestDataCenterCreateSendsWikiMarkup(t *testing.T) {
	f, adapter := newFake(t, false)
	const call = "POST /rest/api/2/issue"
	f.answers[call] = []string{`{"id":"10","key":"OPS-10"}`}
	r := request("")
	body := "subject: [~admin] {code} !x.png!\n\nmessage:\n```\na {NoFormat} b\n```\n\ndva-fingerprint: 0123"
	r.Body = &body
	if _, err := adapter.Create(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	want := "subject: \\[~admin] \\{code} \\!x.png\\!\n\nmessage:\n\n{noformat}\na { NoFormat} b\n{noformat}\n\ndva-fingerprint: 0123"
	if got := f.bodies[call][0]["fields"].(map[string]any)["description"]; got != want {
		t.Errorf("description = %q", got)
	}
}

// The engine allows a body longer than Jira does. The marker must survive the cut.
func TestRenderFitsJiraAndKeepsTheMarker(t *testing.T) {
	long := strings.Repeat("<line> \"quoted\"\n", 3000)
	body := "subject: x\n\nmessage:\n```\n" + long + "```\n\ndva-fingerprint: 0123"
	for _, cloud := range []bool{true, false} {
		a := &adapter{options: Options{Cloud: cloud}}
		var size int
		var text string
		switch out := a.render(body).(type) {
		case node:
			size, text = units(encoded(out)), out.lines()
		case string:
			size, text = units(out), out
		}
		if size > maxUnits || size < maxUnits/2 || !strings.Contains(text, "[cut]") ||
			!strings.HasSuffix(strings.TrimSpace(text), "dva-fingerprint: 0123") {
			t.Errorf("cloud %v: %d units", cloud, size)
		}
	}
}

func TestDataCenterStatusNeedsTheLabel(t *testing.T) {
	f, adapter := newFake(t, false)
	f.answers["GET /rest/api/2/issue/10"] = []string{
		wikiIssue("10", "new"),
		strings.Replace(wikiIssue("10", "new"), `"`+testLabel+`"`, `"other"`, 1),
	}
	with, err := adapter.Status(t.Context(), request("10"))
	if err != nil || with.Fingerprint != "0123" {
		t.Errorf("with the label: %+v, %v", with, err)
	}
	without, err := adapter.Status(t.Context(), request("10"))
	if err != nil || without.Fingerprint != "" {
		t.Errorf("without the label: %+v, %v", without, err)
	}
	if _, err := adapter.Status(t.Context(), request("../myself")); kindOf(err) != tracker.KindInvalid {
		t.Errorf("unsafe id: %v", err)
	}
}

func TestComment(t *testing.T) {
	f, adapter := newFake(t, false)
	f.answers["GET /rest/api/2/issue/10"] = []string{wikiIssue("10", "new")}
	f.answers["POST /rest/api/2/issue/10/comment"] = []string{`{"id":"1"}`}
	if _, err := adapter.Comment(t.Context(), request("10")); err != nil {
		t.Fatal(err)
	}
	if sent := f.bodies["POST /rest/api/2/issue/10/comment"]; len(sent) != 1 || sent[0]["body"] == "" {
		t.Errorf("bodies = %v", sent)
	}
	other := request("10")
	other.Fingerprint = "9999"
	if _, err := adapter.Comment(t.Context(), other); kindOf(err) != tracker.KindInvalid {
		t.Errorf("another fingerprint: %v", err)
	}
}

func TestReopen(t *testing.T) {
	const (
		read = "GET /rest/api/2/issue/10"
		list = "GET /rest/api/2/issue/10/transitions"
		run  = "POST /rest/api/2/issue/10/transitions"
	)
	open := `{"id":"3","name":"Reopen","to":{"statusCategory":{"key":"new"}}}`
	for name, test := range map[string]struct {
		transitions string
		ok          bool
	}{
		"one":         {open + `,{"id":"4","name":"Archive","to":{"statusCategory":{"key":"done"}}}`, true},
		"none":        {`{"id":"4","name":"Start","to":{"statusCategory":{"key":"new"}}}`, false},
		"two":         {open + "," + open, false},
		"to done":     {`{"id":"4","name":"Reopen","to":{"statusCategory":{"key":"done"}}}`, false},
		"no category": {`{"id":"4","name":"Reopen"}`, false},
	} {
		f, adapter := newFake(t, false)
		f.answers[read] = []string{wikiIssue("10", "done")}
		f.answers[list] = []string{`{"transitions":[` + test.transitions + `]}`}
		f.answers[run] = []string{""}
		f.status[run] = http.StatusNoContent
		item, err := adapter.Reopen(t.Context(), request("10"))
		if test.ok {
			sent := f.bodies[run]
			if err != nil || item.State != tracker.StateOpen || len(sent) != 1 {
				t.Errorf("%s: %+v, %v, %v", name, item, err, sent)
				continue
			}
			if ran, _ := sent[0]["transition"].(map[string]any); ran["id"] != "3" {
				t.Errorf("%s: body = %v", name, sent[0])
			}
		} else if kindOf(err) == "" || slices.Contains(f.calls, run) {
			t.Errorf("%s: %v, calls %v", name, err, f.calls)
		}
	}
}

func TestCheckRequiresThePolicyPermissions(t *testing.T) {
	const have = `{"havePermission":true}`
	granted := `{"permissions":{"BROWSE_PROJECTS":` + have + `,"CREATE_ISSUES":` + have + `}}`
	for name, test := range map[string]struct {
		cloud             bool
		comments, reopens bool
		missing           string
	}{
		"cloud, no writes": {cloud: true},
		"comments":         {comments: true, missing: "lacks ADD_COMMENTS in"},
		"reopens":          {reopens: true, missing: "lacks ADD_COMMENTS, TRANSITION_ISSUES in"},
	} {
		f, adapter := newFake(t, test.cloud, func(o *Options) { o.Comments, o.Reopens = test.comments, test.reopens })
		api := "GET /rest/api/2"
		if test.cloud {
			api = "GET /rest/api/3"
		}
		f.answers[api+"/myself"] = []string{`{"displayName":"bot"}`}
		f.answers[api+"/mypermissions"] = []string{granted}
		result, err := adapter.Check(t.Context(), request(""))
		if test.missing != "" {
			if kindOf(err) != tracker.KindAuth || !strings.Contains(err.Error(), test.missing) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		query := f.queries[api+"/mypermissions"]
		if err != nil || result.Principal != "bot" || result.FindConsistency != tracker.ConsistencyImmediate ||
			len(query) != 1 || query[0] != "permissions=BROWSE_PROJECTS%2CCREATE_ISSUES&projectKey=OPS" {
			t.Errorf("%s: %+v, %v, %v", name, result, err, query)
		}
	}
}

func TestRemoteErrorTextIsNotTheMessage(t *testing.T) {
	f, adapter := newFake(t, true)
	const call = "POST /rest/api/3/issue"
	pair := base64.StdEncoding.EncodeToString([]byte(testEmail + ":" + testToken))
	f.answers[call] = []string{`{"errorMessages":["no: ` + pair + `"]}`}
	f.status[call] = http.StatusBadRequest
	_, err := adapter.Create(t.Context(), request(""))
	failure, ok := errors.AsType[*tracker.Error](err)
	if !ok || failure.Kind != tracker.KindInvalid || strings.Contains(failure.Message, "no:") ||
		strings.Contains(failure.Response, pair) || !strings.Contains(failure.Response, "[redacted]") {
		t.Errorf("error = %#v", err)
	}
}

func TestCheckNeedsEachPermission(t *testing.T) {
	const browse, create, comment, transition = "BROWSE_PROJECTS", "CREATE_ISSUES", "ADD_COMMENTS", "TRANSITION_ISSUES"
	for name, test := range map[string]struct {
		comments, reopens bool
		granted           []string
		missing           string // empty for success
	}{
		"no browse":                       {false, false, []string{create, comment, transition}, browse},
		"no create":                       {false, false, []string{browse, comment, transition}, create},
		"comments without transition":     {true, false, []string{browse, create, comment}, ""},
		"reopens without comment right":   {false, true, []string{browse, create, transition}, comment},
		"reopens without transition":      {false, true, []string{browse, create, comment}, transition},
		"comments and reopens, all given": {true, true, []string{browse, create, comment, transition}, ""},
	} {
		for _, cloud := range []bool{false, true} {
			f, adapter := newFake(t, cloud, func(o *Options) { o.Comments, o.Reopens = test.comments, test.reopens })
			api, consistency := "GET /rest/api/2", tracker.ConsistencyLagged
			if cloud {
				api, consistency = "GET /rest/api/3", tracker.ConsistencyImmediate
			}
			permissions := map[string]map[string]bool{}
			for _, permission := range []string{browse, create, comment, transition} {
				permissions[permission] = map[string]bool{"havePermission": slices.Contains(test.granted, permission)}
			}
			answer, err := json.Marshal(map[string]any{"permissions": permissions})
			if err != nil {
				t.Fatal(err)
			}
			f.answers[api+"/myself"] = []string{`{"displayName":"bot"}`}
			f.answers[api+"/mypermissions"] = []string{string(answer)}
			result, err := adapter.Check(t.Context(), request(""))
			if test.missing != "" {
				if kindOf(err) != tracker.KindAuth || !strings.Contains(err.Error(), "lacks "+test.missing+" in project OPS") {
					t.Errorf("%s, cloud %v: %v", name, cloud, err)
				}
				continue
			}
			if err != nil || result.FindConsistency != consistency || !result.HasStatus {
				t.Errorf("%s, cloud %v: %+v, %v", name, cloud, result, err)
			}
		}
	}
}

// sendOne reports one new problem through the engine.
func sendOne(t *testing.T, adapter tracker.Adapter) {
	t.Helper()
	client := tracker.NewClient(adapter, tracker.NewRedactor(nil, tracker.Paths{}, false), 0)
	item := tracker.Item{Fingerprint: "0123", Label: testLabel, Title: "title", Body: "dva-fingerprint: 0123"}
	results, _ := tracker.Send(t.Context(), client, tracker.Policy{}, "ops", []tracker.Item{item})
	if len(results) != 1 {
		t.Fatalf("results = %+v", results)
	}
	result := results[0]
	if result.Outcome != tracker.OutcomeCreated || result.ID != "10" || result.Err != nil ||
		strings.Contains(strings.Join(result.Warnings, " "), "not confirmed") {
		t.Errorf("result = %+v", result)
	}
}

const mayCreate = `{"permissions":{"BROWSE_PROJECTS":{"havePermission":true},"CREATE_ISSUES":{"havePermission":true}}}`

func TestCloudConfirmsACreateThroughReconcileIssues(t *testing.T) {
	f, adapter := newFake(t, true)
	const search = "POST /rest/api/3/search/jql"
	f.answers["GET /rest/api/3/myself"] = []string{`{"displayName":"bot"}`}
	f.answers["GET /rest/api/3/mypermissions"] = []string{mayCreate}
	f.answers["POST /rest/api/3/issue"] = []string{`{"id":"10","key":"OPS-10"}`}
	f.answers[search] = []string{`{"issues":[]}`, `{"issues":[` + adfIssue("10", "new") + `]}`}
	sendOne(t, adapter)
	bodies := f.bodies[search]
	if len(bodies) != 2 || bodies[0]["reconcileIssues"] != nil {
		t.Fatalf("bodies = %v", bodies)
	}
	if ids, _ := bodies[1]["reconcileIssues"].([]any); len(ids) != 1 || ids[0] != float64(10) {
		t.Errorf("reconcileIssues = %v", bodies[1]["reconcileIssues"])
	}
}

func TestDataCenterConfirmsACreateThroughGetIssue(t *testing.T) {
	f, adapter := newFake(t, false)
	f.answers["GET /rest/api/2/myself"] = []string{`{"displayName":"bot"}`}
	f.answers["GET /rest/api/2/mypermissions"] = []string{mayCreate}
	f.answers["GET /rest/api/2/search"] = []string{`{"total":0,"issues":[]}`}
	f.answers["POST /rest/api/2/issue"] = []string{`{"id":"10","key":"OPS-10"}`}
	f.answers["GET /rest/api/2/issue/10"] = []string{wikiIssue("10", "new")}
	sendOne(t, adapter)
	want := []string{
		"GET /rest/api/2/myself", "GET /rest/api/2/mypermissions", "GET /rest/api/2/search",
		"POST /rest/api/2/issue", "GET /rest/api/2/issue/10",
	}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls = %v", f.calls)
	}
}
