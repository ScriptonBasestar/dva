package github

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
	"time"

	"github.com/ScriptonBasestar/dva/internal/tracker"
)

const (
	testToken = "test-token-0123456789"
	testLabel = "dva-fp-0123"
)

// fake answers by "METHOD path?query" below /api/v3 and records the calls.
type fake struct {
	url     string
	answers map[string]string
	status  map[string]int
	calls   []string
	bodies  map[string]map[string]any
}

func newFake(t *testing.T) (*fake, tracker.Adapter) {
	t.Helper()
	f := &fake{answers: map[string]string{}, status: map[string]int{}, bodies: map[string]map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target := strings.TrimPrefix(r.URL.RequestURI(), "/api/v3")
		call := r.Method + " " + target
		f.calls = append(f.calls, call)
		data, _ := io.ReadAll(r.Body)
		if r.Header.Get("Authorization") != "Bearer "+testToken || strings.Contains(target+string(data), testToken) {
			t.Errorf("%s: the token is not only in the Authorization header", call)
		}
		if len(data) > 0 {
			body := map[string]any{}
			if err := json.Unmarshal(data, &body); err != nil {
				t.Errorf("%s: %v", call, err)
			}
			f.bodies[call] = body
		}
		answer, known := f.answers[call]
		status := f.status[call]
		if !known && status == 0 {
			status = http.StatusNotFound
		}
		if strings.Contains(call, "page=1") || call == "GET /repos/o/r/issues?state=all&labels="+testLabel {
			if _, ok := f.answers["GET /repos/o/r/issues?page=2"]; ok {
				w.Header().Set("Link", "<"+f.url+"/api/v3/repos/o/r/issues?page=2>; rel=\"next\"")
			}
		}
		if status != 0 {
			w.WriteHeader(status)
		}
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	f.url = server.URL
	adapter, err := New(Options{
		BaseURL: server.URL + "/api/v3", Repository: "o/r", TokenEnv: "X_TOKEN",
		LookupEnv: func(string) (string, bool) { return testToken, true },
	})
	if err != nil {
		t.Fatal(err)
	}
	return f, adapter
}

func request(id string) tracker.Request {
	title, body := "title", "text\n\ndva-fingerprint: 0123"
	r := tracker.Request{Fingerprint: "0123", Label: testLabel, Labels: []string{"dva", testLabel}, Title: &title, Body: &body}
	if id != "" {
		r.ID = &id
	}
	return r
}

const openIssue = `{"number":7,"html_url":"https://github.com/o/r/issues/7","state":"open",
"body":"x\r\ndva-fingerprint: 0123","labels":[{"name":"dva-fp-0123"}],
"created_at":"2026-12-01T00:00:00Z","updated_at":"2026-12-02T00:00:00Z"}`

func TestNeedsToken(t *testing.T) {
	_, err := New(Options{Repository: "o/r", TokenEnv: "X_TOKEN", LookupEnv: func(string) (string, bool) { return "", false }})
	if failure, ok := errors.AsType[*tracker.Error](err); !ok || failure.Kind != tracker.KindAuth {
		t.Errorf("error = %v", err)
	}
}

func TestFindFollowsPagesAndDropsPullRequests(t *testing.T) {
	f, adapter := newFake(t)
	f.answers["GET /repos/o/r/issues?state=all&labels="+testLabel] = `[` + openIssue + `,
{"number":8,"state":"open","body":"dva-fingerprint: 0123","pull_request":{}}]`
	f.answers["GET /repos/o/r/issues?page=2"] = `[{"number":3,"state":"closed","body":"dva-fingerprint: other",
"html_url":"https://github.com/o/r/issues/3"}]`
	items, err := adapter.Find(t.Context(), request(""))
	if err != nil || len(items) != 2 {
		t.Fatalf("items = %+v, %v", items, err)
	}
	if items[0].ID != "7" || items[0].State != tracker.StateOpen || items[0].Fingerprint != "0123" ||
		items[1].ID != "3" || items[1].State != tracker.StateClosed || items[1].Fingerprint != "other" {
		t.Errorf("items = %+v", items)
	}
}

func TestCreateNeedsTheLabel(t *testing.T) {
	f, adapter := newFake(t)
	f.answers["POST /repos/o/r/issues"] = openIssue
	item, err := adapter.Create(t.Context(), request(""))
	if err != nil || item.ID != "7" {
		t.Fatalf("item = %+v, %v", item, err)
	}
	if labels, _ := json.Marshal(f.bodies["POST /repos/o/r/issues"]["labels"]); string(labels) != `["dva","dva-fp-0123"]` {
		t.Errorf("labels = %s", labels)
	}
	f.answers["POST /repos/o/r/issues"] = strings.Replace(openIssue, `{"name":"dva-fp-0123"}`, "", 1)
	_, err = adapter.Create(t.Context(), request(""))
	failure, ok := errors.AsType[*tracker.Error](err)
	if !ok || failure.Kind != tracker.KindInvalid || failure.Item == nil || failure.Item.URL != "https://github.com/o/r/issues/7" {
		t.Errorf("error = %#v", err)
	}
}

func TestCheck(t *testing.T) {
	for name, test := range map[string]struct {
		userStatus int
		repository string
		warnings   int
		kind       tracker.ErrorKind
	}{
		"push":           {0, `{"permissions":{"push":true}}`, 0, ""},
		"app token":      {http.StatusForbidden, `{"permissions":{"push":true}}`, 0, ""},
		"no push":        {0, `{"permissions":{"push":false,"pull":true}}`, 0, tracker.KindAuth},
		"no permissions": {0, `{}`, 1, ""},
		"bad token":      {http.StatusUnauthorized, `{}`, 0, tracker.KindAuth},
	} {
		t.Run(name, func(t *testing.T) {
			f, adapter := newFake(t)
			f.answers["GET /user"] = `{"login":"bot"}`
			f.status["GET /user"] = test.userStatus
			f.answers["GET /repos/o/r"] = test.repository
			result, err := adapter.Check(t.Context(), request(""))
			if test.kind != "" {
				if failure, ok := errors.AsType[*tracker.Error](err); !ok || failure.Kind != test.kind {
					t.Errorf("error = %v", err)
				}
				return
			}
			if err != nil || len(result.Warnings) != test.warnings || result.FindStates != tracker.FindStatesAll ||
				result.FindConsistency != tracker.ConsistencyImmediate || !result.HasStatus {
				t.Errorf("result = %+v, %v", result, err)
			}
		})
	}
}

func TestCommentReopenStatus(t *testing.T) {
	f, adapter := newFake(t)
	f.answers["GET /repos/o/r/issues/7"] = openIssue
	f.answers["POST /repos/o/r/issues/7/comments"] = `{"id":1}`
	f.answers["PATCH /repos/o/r/issues/7"] = openIssue
	if item, err := adapter.Comment(t.Context(), request("7")); err != nil || item.ID != "7" {
		t.Errorf("comment = %+v, %v", item, err)
	}
	if _, err := adapter.Reopen(t.Context(), request("7")); err != nil || f.bodies["PATCH /repos/o/r/issues/7"]["state"] != "open" {
		t.Errorf("reopen: %v, %v", err, f.bodies)
	}
	other := request("7")
	other.Fingerprint = "9999"
	f.calls = nil
	if _, err := adapter.Comment(t.Context(), other); err == nil || !slices.Equal(f.calls, []string{"GET /repos/o/r/issues/7"}) {
		t.Errorf("comment on a changed issue: %v, calls %v", err, f.calls)
	}
	f.calls = nil
	if _, err := adapter.Status(t.Context(), request("7/../../x")); err == nil || len(f.calls) != 0 {
		t.Errorf("unsafe id: %v, calls %v", err, f.calls)
	}
}

// GitHub returns 30 issues per page: closed items beyond the first page must not be missed.
func TestFindReadsClosedItemsBeyondOnePage(t *testing.T) {
	f, adapter := newFake(t)
	var first []string
	for number := 1; number <= 30; number++ {
		first = append(first, fmt.Sprintf(`{"number":%d,"state":"closed","body":"dva-fingerprint: 0123"}`, number))
	}
	f.answers["GET /repos/o/r/issues?state=all&labels="+testLabel] = "[" + strings.Join(first, ",") + "]"
	f.answers["GET /repos/o/r/issues?page=2"] = `[{"number":31,"state":"closed","body":"dva-fingerprint: 0123"}]`
	items, err := adapter.Find(t.Context(), request(""))
	if err != nil || len(items) != 31 || items[30].ID != "31" || items[30].State != tracker.StateClosed {
		t.Errorf("%d items, %v", len(items), err)
	}
}

func TestStatusReadsTheIssue(t *testing.T) {
	const call = "GET /repos/o/r/issues/7"
	for state, want := range map[string]tracker.State{"open": tracker.StateOpen, "closed": tracker.StateClosed} {
		f, adapter := newFake(t)
		f.answers[call] = strings.Replace(openIssue, `"state":"open"`, `"state":"`+state+`"`, 1)
		item, err := adapter.Status(t.Context(), request("7"))
		if err != nil || item.ID != "7" || item.URL != "https://github.com/o/r/issues/7" || item.State != want || item.Fingerprint != "0123" ||
			!item.CreatedAt.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) ||
			!item.UpdatedAt.Equal(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)) {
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

// One closed issue more than a default page of 30 holds.
func TestIdempotencyKeyCoversEveryPage(t *testing.T) {
	f, adapter := newFake(t)
	var ids, issues []string
	for n := 1; n <= 31; n++ {
		ids = append(ids, fmt.Sprint(n))
		issues = append(issues, fmt.Sprintf(`{"number":%d,"html_url":"https://github.com/o/r/issues/%d","state":"closed",
"body":"dva-fingerprint: 0123"}`, n, n))
	}
	f.answers["GET /repos/o/r/issues?state=all&labels="+testLabel] = "[" + strings.Join(issues[:30], ",") + "]"
	f.answers["GET /repos/o/r/issues?page=2"] = "[" + issues[30] + "]"
	recorder := &keyRecorder{Adapter: adapter}
	client := tracker.NewClient(recorder, tracker.NewRedactor(nil, tracker.Paths{}, false), 0)
	item := tracker.Item{Fingerprint: "0123", Label: testLabel}
	tracker.NewEngine(client, tracker.CheckResult{}, tracker.Policy{}).Report(t.Context(), item)
	if want := item.IdempotencyKey(ids...); recorder.key != want {
		t.Errorf("key = %q, want %q (%v)", recorder.key, want, f.calls)
	}
}
