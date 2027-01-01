package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	testLabel = "dva-fp-0123"
	project   = "/projects/group%2Fsample"
)

// fake answers by "METHOD path?query" below /api/v4. next is the X-Next-Page of a call.
type fake struct {
	answers map[string]string
	next    map[string]string
	calls   []string
	bodies  map[string]map[string]any
}

func newFake(t *testing.T) (*fake, tracker.Adapter) {
	t.Helper()
	f := &fake{answers: map[string]string{}, next: map[string]string{}, bodies: map[string]map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := strings.TrimPrefix(r.URL.RequestURI(), "/api/v4")
		call := r.Method + " " + target
		f.calls = append(f.calls, call)
		data, _ := io.ReadAll(r.Body)
		if r.Header.Get("Private-Token") != testToken || strings.Contains(target+string(data), testToken) {
			t.Errorf("%s: the token is not only in the Private-Token header", call)
		}
		if len(data) > 0 {
			body := map[string]any{}
			if err := json.Unmarshal(data, &body); err != nil {
				t.Errorf("%s: %v", call, err)
			}
			f.bodies[call] = body
		}
		answer, known := f.answers[call]
		if !known {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if next, ok := f.next[call]; ok {
			w.Header().Set("X-Next-Page", next)
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	adapter, err := New(Options{
		BaseURL: server.URL + "/", Project: "group/sample", TokenEnv: "X_TOKEN",
		LookupEnv: func(string) (string, bool) { return testToken, true },
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, adapter
}

func request(id string) tracker.Request {
	title, body := "title", "text\n/close\n\ndva-fingerprint: 0123"
	r := tracker.Request{Fingerprint: "0123", Label: testLabel, Labels: []string{"dva", testLabel}, Title: &title, Body: &body}
	if id != "" {
		r.ID = &id
	}
	return r
}

const openIssue = `{"iid":7,"web_url":"https://gitlab.example.com/group/sample/-/issues/7","state":"opened",
"description":"x\r\ndva-fingerprint: 0123","labels":["dva","dva-fp-0123"]}`

func TestFindFollowsPages(t *testing.T) {
	f, adapter := newFake(t)
	first := "GET " + project + "/issues?labels=" + testLabel
	f.answers[first] = `[` + openIssue + `]`
	f.next[first] = "2"
	f.answers[first+"&page=2"] = `[{"iid":3,"state":"closed","description":null,
"web_url":"https://gitlab.example.com/group/sample/-/issues/3"}]`
	f.next[first+"&page=2"] = ""
	items, err := adapter.Find(t.Context(), request(""))
	if err != nil || len(items) != 2 {
		t.Fatalf("items = %+v, %v (%v)", items, err, f.calls)
	}
	if items[0].ID != "7" || items[0].State != tracker.StateOpen || items[0].Fingerprint != "0123" ||
		items[1].ID != "3" || items[1].State != tracker.StateClosed || items[1].Fingerprint != "" {
		t.Errorf("items = %+v", items)
	}
}

func TestCreate(t *testing.T) {
	f, adapter := newFake(t)
	call := "POST " + project + "/issues"
	f.answers[call] = openIssue
	item, err := adapter.Create(t.Context(), request(""))
	if err != nil || item.ID != "7" || item.State != tracker.StateOpen {
		t.Fatalf("item = %+v, %v", item, err)
	}
	if body := f.bodies[call]; body["labels"] != "dva,dva-fp-0123" || body["description"] != "text\n /close\n\ndva-fingerprint: 0123" {
		t.Errorf("body = %#v", body)
	}
	f.answers[call] = strings.Replace(openIssue, `,"dva-fp-0123"`, "", 1)
	_, err = adapter.Create(t.Context(), request(""))
	failure, ok := errors.AsType[*tracker.Error](err)
	if !ok || failure.Kind != tracker.KindInvalid || failure.Item == nil || failure.Item.ID != "7" {
		t.Errorf("error = %#v", err)
	}
}

func TestCheckAccessLevel(t *testing.T) {
	for name, test := range map[string]struct {
		project, member string
		admin, ok       bool
	}{
		"planner":       {`{"permissions":{"project_access":{"access_level":15}}}`, "", false, true},
		"group":         {`{"permissions":{"project_access":null,"group_access":{"access_level":40}}}`, "", false, true},
		"invited group": {`{"permissions":{}}`, `{"access_level":30}`, false, true},
		"administrator": {`{"permissions":{}}`, "", true, true},
		"guest":         {`{"permissions":{"project_access":{"access_level":10}}}`, `{"access_level":10}`, false, false},
		"not a member":  {`{"permissions":{}}`, "", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			f, adapter := newFake(t)
			user := `{"id":5,"username":"bot"}`
			if test.admin {
				user = `{"id":5,"username":"bot","is_admin":true}`
			}
			f.answers["GET /user"] = user
			f.answers["GET "+project] = test.project
			if test.member != "" {
				f.answers["GET "+project+"/members/all/5"] = test.member
			}
			result, err := adapter.Check(t.Context(), request(""))
			if test.ok {
				if err != nil || result.Principal != "bot" || result.FindStates != tracker.FindStatesAll || !result.HasStatus {
					t.Errorf("result = %+v, %v", result, err)
				}
				return
			}
			if failure, ok := errors.AsType[*tracker.Error](err); !ok || failure.Kind != tracker.KindAuth {
				t.Errorf("error = %v", err)
			}
		})
	}
}

func TestCommentAndReopen(t *testing.T) {
	f, adapter := newFake(t)
	f.answers["GET "+project+"/issues/7"] = openIssue
	f.answers["POST "+project+"/issues/7/notes"] = `{"id":1}`
	f.answers["PUT "+project+"/issues/7"] = openIssue
	r := request("7")
	note := "/close\nseen again"
	r.Body = &note
	if item, err := adapter.Comment(t.Context(), r); err != nil || item.ID != "7" {
		t.Errorf("comment = %+v, %v", item, err)
	}
	if body := f.bodies["POST "+project+"/issues/7/notes"]["body"]; body != " /close\nseen again" {
		t.Errorf("note = %q", body)
	}
	if _, err := adapter.Reopen(t.Context(), r); err != nil || f.bodies["PUT "+project+"/issues/7"]["state_event"] != "reopen" {
		t.Errorf("reopen: %v, %v", err, f.bodies)
	}
}

// GitLab returns 20 issues per page: closed items beyond the first page must not be missed.
func TestFindReadsClosedItemsBeyondOnePage(t *testing.T) {
	f, adapter := newFake(t)
	var first []string
	for iid := 1; iid <= 20; iid++ {
		first = append(first, fmt.Sprintf(`{"iid":%d,"state":"closed","description":"dva-fingerprint: 0123"}`, iid))
	}
	call := "GET " + project + "/issues?labels=" + testLabel
	f.answers[call] = "[" + strings.Join(first, ",") + "]"
	f.next[call] = "2"
	f.answers[call+"&page=2"] = `[{"iid":21,"state":"closed","description":"dva-fingerprint: 0123"}]`
	items, err := adapter.Find(t.Context(), request(""))
	if err != nil || len(items) != 21 || items[20].ID != "21" || items[20].State != tracker.StateClosed {
		t.Errorf("%d items, %v", len(items), err)
	}
}

func TestStatusReadsTheIssue(t *testing.T) {
	const call = "GET " + project + "/issues/7"
	for state, want := range map[string]tracker.State{"opened": tracker.StateOpen, "closed": tracker.StateClosed} {
		f, adapter := newFake(t)
		f.answers[call] = strings.Replace(openIssue, `"state":"opened"`, `"state":"`+state+`"`, 1)
		item, err := adapter.Status(t.Context(), request("7"))
		if err != nil || item.ID != "7" || item.URL != "https://gitlab.example.com/group/sample/-/issues/7" ||
			item.State != want || item.Fingerprint != "0123" {
			t.Errorf("%s: item = %+v, %v", state, item, err)
		}
		if !slices.Equal(f.calls, []string{call}) {
			t.Errorf("%s: calls = %v", state, f.calls)
		}
	}
}

// keyRecorder keeps the idempotency key of a create and stops there.
type keyRecorder struct {
	tracker.Adapter
	key string
}

func (k *keyRecorder) Create(_ context.Context, request tracker.Request) (tracker.RemoteItem, error) {
	k.key = *request.IdempotencyKey
	return tracker.RemoteItem{}, tracker.Errorf(tracker.KindInvalid, "recorded")
}

// One closed issue more than a default page of 20 holds.
func TestIdempotencyKeyCoversEveryPage(t *testing.T) {
	f, adapter := newFake(t)
	var ids, issues []string
	for n := 1; n <= 21; n++ {
		ids = append(ids, fmt.Sprint(n))
		issues = append(issues, fmt.Sprintf(`{"iid":%d,"web_url":"https://gitlab.example.com/group/sample/-/issues/%d","state":"closed",
"description":"dva-fingerprint: 0123"}`, n, n))
	}
	first := "GET " + project + "/issues?labels=" + testLabel
	f.answers[first] = "[" + strings.Join(issues[:20], ",") + "]"
	f.next[first] = "2"
	f.answers[first+"&page=2"] = "[" + issues[20] + "]"
	f.next[first+"&page=2"] = ""
	recorder := &keyRecorder{Adapter: adapter}
	client := tracker.NewClient(recorder, tracker.NewRedactor(nil, tracker.Paths{}, false), 0)
	item := tracker.Item{Fingerprint: "0123", Label: testLabel}
	tracker.NewEngine(client, tracker.CheckResult{}, tracker.Policy{}).Report(t.Context(), item)
	if want := item.IdempotencyKey(ids...); recorder.key != want {
		t.Errorf("key = %q, want %q (%v)", recorder.key, want, f.calls)
	}
}
