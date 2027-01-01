package rest

import (
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/tracker"
)

const testToken = "test-token-0123456789"

func testClient(t *testing.T, base string) *Client {
	t.Helper()
	client, err := New(Options{BaseURL: base, Header: http.Header{"Authorization": {"Bearer " + testToken}}, Secrets: []string{testToken}})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func serve(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server
}

func kindOf(err error) tracker.ErrorKind {
	if failure, ok := errors.AsType[*tracker.Error](err); ok {
		return failure.Kind
	}
	return ""
}

func TestNewRefusesUnsafeBase(t *testing.T) {
	for base, ok := range map[string]bool{
		"https://tracker.example.com": true, "http://127.0.0.1:8080": true, "http://localhost/api": true,
		"http://[::1]:1": true, "http://tracker.example.com": false, "http://127.0.0.1.example.com": false,
		"https://user:pass@tracker.example.com": false, "ftp://tracker.example.com": false, "tracker.example.com": false,
	} {
		if _, err := New(Options{BaseURL: base}); (err == nil) != ok {
			t.Errorf("%s: error = %v", base, err)
		}
	}
	if _, err := New(Options{BaseURL: "http://tracker.example.com", InsecureHTTP: true}); err != nil {
		t.Errorf("insecure_http: %v", err)
	}
}

func TestCAFile(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{}`)) }))
	t.Cleanup(server.Close)
	if _, err := testClient(t, server.URL).Do(t.Context(), http.MethodGet, "/x", nil, nil); kindOf(err) != tracker.KindUnavailable {
		t.Errorf("unknown authority: %v", err)
	}
	file := filepath.Join(t.TempDir(), "ca.pem")
	data := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	client, err := New(Options{BaseURL: server.URL, CAFile: file})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Do(t.Context(), http.MethodGet, "/x", nil, nil); err != nil {
		t.Errorf("with ca_file: %v", err)
	}
	if err := os.WriteFile(file, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{BaseURL: server.URL, CAFile: file}); kindOf(err) != tracker.KindInvalid {
		t.Errorf("empty ca_file: %v", err)
	}
}

func TestRedirects(t *testing.T) {
	other := serve(t, func(http.ResponseWriter, *http.Request) { t.Error("the other origin was contacted") })
	writes := 0
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.Redirect(w, r, other.URL+"/away", http.StatusFound)
		case "/moved":
			http.Redirect(w, r, "/here", http.StatusMovedPermanently)
		case "/write":
			writes++
			http.Redirect(w, r, "/here", http.StatusTemporaryRedirect)
		case "/written":
			writes++
			http.Redirect(w, r, "/here", http.StatusSeeOther)
		case "/here":
			if r.Method != http.MethodGet || writes != 0 {
				t.Errorf("redirected write: %s", r.Method)
			}
			_, _ = w.Write([]byte(`{}`))
		}
	})
	client := testClient(t, server.URL)
	if _, err := client.Do(t.Context(), http.MethodGet, "/away", nil, nil); kindOf(err) != tracker.KindInvalid {
		t.Errorf("cross origin: %v", err)
	}
	if _, err := client.Do(t.Context(), http.MethodGet, "/moved", nil, nil); err != nil {
		t.Errorf("same origin read: %v", err)
	}
	if _, err := client.Do(t.Context(), http.MethodPost, "/write", map[string]string{}, nil); kindOf(err) != tracker.KindInvalid || writes != 1 {
		t.Errorf("307 write: %v, sent %d times", err, writes)
	}
	writes = 0
	if _, err := client.Do(t.Context(), http.MethodPost, "/written", map[string]string{}, nil); kindOf(err) != tracker.KindProtocol || writes != 1 {
		t.Errorf("303 write: %v, sent %d times", err, writes)
	}
}

func TestFailures(t *testing.T) {
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		status := map[string]int{
			"/401": 401, "/403": 403, "/limit": 403, "/404": 404, "/410": 410,
			"/422": 422, "/429": 429, "/500": 500,
		}[r.URL.Path]
		if r.URL.Path == "/limit" {
			w.Header().Set("X-RateLimit-Remaining", "0")
		}
		if status == 0 {
			_, _ = w.Write([]byte("<html>"))
			return
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte("refused:\n" + r.Header.Get("Authorization")))
	})
	client := testClient(t, server.URL)
	for path, want := range map[string]tracker.ErrorKind{
		"/401": tracker.KindAuth, "/403": tracker.KindAuth, "/limit": tracker.KindRateLimited,
		"/404": tracker.KindNotFound, "/410": tracker.KindNotFound, "/422": tracker.KindInvalid,
		"/429": tracker.KindRateLimited, "/500": tracker.KindUnavailable, "/html": tracker.KindProtocol,
	} {
		var out map[string]any
		_, err := client.Do(t.Context(), http.MethodGet, path, nil, &out)
		if kindOf(err) != want {
			t.Errorf("%s: %v, want %s", path, err, want)
		}
		failure, ok := errors.AsType[*tracker.Error](err)
		if ok && (strings.Contains(failure.Message+failure.Response, testToken) || strings.Contains(failure.Message, "refused")) {
			t.Errorf("%s: message %q, response %q", path, failure.Message, failure.Response)
		}
	}
}

func TestAnswerSize(t *testing.T) {
	server := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`"` + strings.Repeat("a", maxResponseBytes) + `"`))
	})
	var out string
	if _, err := testClient(t, server.URL).Do(t.Context(), http.MethodGet, "/big", nil, &out); kindOf(err) != tracker.KindProtocol {
		t.Errorf("error = %v", err)
	}
}

func TestNextLink(t *testing.T) {
	client := testClient(t, "https://tracker.example.com/api/v3")
	const next = "https://tracker.example.com/api/v3/items?page=2"
	for header, want := range map[string]string{
		"": "",
		`<https://tracker.example.com/api/v3/items?page=1>; rel="prev"`:   "",
		`<` + next + `>; rel="next", <` + next + `9>; rel="last"`:         next,
		`<https://tracker.example.com:443/api/v3/items?page=2>; rel=next`: "https://tracker.example.com:443/api/v3/items?page=2",
		`<https://evil.example.com/api/v3/items>; rel="next"`:             "error",
		`<http://tracker.example.com/api/v3/items>; rel="next"`:           "error",
		`<https://tracker.example.com:8443/api/v3/items>; rel="next"`:     "error",
		`<https://tracker.example.com/other>; rel="next"`:                 "error",
		`<https://tracker.example.com/api/v3-old/items>; rel="next"`:      "error",
		`<https://tracker.example.com/api/v3/%2e%2e/admin>; rel="next"`:   "error",
		`<https://user@tracker.example.com/api/v3/items>; rel="next"`:     "error",
		`</api/v3/items?page=2>; rel="next"`:                              "error",
	} {
		response := Response{Header: http.Header{}}
		if header != "" {
			response.Header.Set("Link", header)
		}
		got, err := client.NextLink(response)
		if err != nil {
			got = "error"
		}
		if got != want {
			t.Errorf("%s: %q (%v), want %q", header, got, err, want)
		}
	}
}

func TestPagesEnds(t *testing.T) {
	calls := 0
	err := Pages("first", func(string) (string, error) { calls++; return "again", nil })
	if kindOf(err) != tracker.KindProtocol || calls != maxPages {
		t.Errorf("error = %v after %d pages", err, calls)
	}
}

func TestCredentials(t *testing.T) {
	for value, ok := range map[string]bool{
		testToken: true, "": false, testToken + "\n": false, testToken + "\r\n": false, " " + testToken: false,
		"a\x00b": false, "a\x7fb": false, "tök": false,
	} {
		lookup := func(string) (string, bool) { return value, value != "" }
		got, err := Token(lookup, "tracker.x.token_env", "X_TOKEN")
		if ok != (err == nil) || ok && got != value || !ok && kindOf(err) != tracker.KindAuth {
			t.Errorf("%q: %q, %v", value, got, err)
		}
		if err != nil && value != "" && strings.Contains(err.Error(), value) {
			t.Errorf("the error holds the value: %v", err)
		}
	}
	colon := func(string) (string, bool) { return "a:b@example.com", true }
	if _, err := Account(colon, "tracker.jira.email_env", "X_EMAIL"); kindOf(err) != tracker.KindAuth {
		t.Errorf("colon: %v", err)
	}
}

func TestSegment(t *testing.T) {
	for value, want := range map[string]string{
		"group/sample": "group%2Fsample", "42": "42", "a b?c#": "a%20b%3Fc%23",
		"": "", ".": "", "..": "", "group/..": "", "group//x": "",
	} {
		got, err := Segment(value)
		if got != want || (want == "") != (err != nil) {
			t.Errorf("%q: %q, %v", value, got, err)
		}
	}
}

func TestFingerprint(t *testing.T) {
	for body, want := range map[string]string{
		"":     "",
		"text": "",
		"```\ndva-fingerprint: planted\n```\n\ndva-fingerprint: real": "real",
		"dva-fingerprint: real\r\n\r\nedited in a browser\r\n":        "real",
		"see dva-fingerprint: inline\n":                               "",
		"dva-fingerprint: first\ntext\ndva-fingerprint: last  \n\n":   "last",
	} {
		if got := Fingerprint(body); got != want {
			t.Errorf("%q: %q, want %q", body, got, want)
		}
	}
}
