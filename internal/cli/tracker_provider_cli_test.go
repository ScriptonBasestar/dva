package cli

import (
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/procgroup"
	"github.com/ScriptonBasestar/dva/internal/tracker"
)

// providerGitHub is a GitHub server that keeps issues and never reports the permissions of the
// token. A call in refuse gets that status and an answer that repeats the credential.
type providerGitHub struct {
	refuse map[string]int

	mu     sync.Mutex
	calls  []string
	issues []map[string]any
}

func (g *providerGitHub) count(call string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := 0
	for _, made := range g.calls {
		if made == call {
			n++
		}
	}
	return n
}

func (g *providerGitHub) answer(w http.ResponseWriter, call, label, authorization string, body []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, call)
	if status := g.refuse[call]; status != 0 {
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"message":"refused %s"}`, authorization)
		return
	}
	var out any
	switch call {
	case "GET /user":
		out = map[string]any{"login": "bot"}
	case "GET /repos/o/r":
		out = map[string]any{"full_name": "o/r"}
	case "GET /repos/o/r/issues":
		found := []map[string]any{}
		for _, issue := range g.issues {
			if slices.ContainsFunc(issue["labels"].([]map[string]string), func(l map[string]string) bool { return l["name"] == label }) {
				found = append(found, issue)
			}
		}
		out = found
	case "POST /repos/o/r/issues":
		var request struct {
			Body   string   `json:"body"`
			Labels []string `json:"labels"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		labels := []map[string]string{}
		for _, name := range request.Labels {
			labels = append(labels, map[string]string{"name": name})
		}
		n := len(g.issues) + 1
		issue := map[string]any{
			"number": n, "html_url": fmt.Sprintf("https://github.com/o/r/issues/%d", n),
			"state": "open", "body": request.Body, "labels": labels,
		}
		g.issues = append(g.issues, issue)
		out = issue
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	_ = json.NewEncoder(w).Encode(out)
}

// providerGitHubConfig starts the server behind TLS and returns a config that trusts it only
// through a ca_file beside dva.yml.
func providerGitHubConfig(t *testing.T, refuse map[string]int) (*config.Config, *providerGitHub) {
	t.Helper()
	g := &providerGitHub{refuse: refuse}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		authorization := r.Header.Get("Authorization")
		if authorization != "Bearer "+trackerTestSecret || strings.Contains(r.URL.String()+string(body), trackerTestSecret) {
			t.Errorf("%s %s: the token is not only in the Authorization header", r.Method, r.URL.Path)
		}
		call := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v3")
		g.answer(w, call, r.URL.Query().Get("labels"), authorization, body)
	}))
	t.Cleanup(server.Close)
	t.Setenv("DVA_TEST_TRACKER_TOKEN", trackerTestSecret)
	dir := t.TempDir()
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	text := "tracker:\n  project_key: sample-api\n  provider: github\n  github:\n    base_url: " + server.URL +
		"/api/v3\n    repository: o/r\n    token_env: DVA_TEST_TRACKER_TOKEN\n    ca_file: ca.pem\n" + trackerTestEvents + trackerTestCI
	for name, data := range map[string][]byte{"ca.pem": certificate, "dva.yml": []byte(text)} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := config.Load(dir, config.CollectEntryProblems())
	if err != nil {
		t.Fatal(err)
	}
	return c, g
}

const providerPermissionWarning = "GitHub did not report the permissions of the token"

func TestTrackerCheckWarnsWithoutGitHubPermissions(t *testing.T) {
	c, g := providerGitHubConfig(t, nil)
	out, err := runTrackerCheck(t, c, false)
	if err != nil || !strings.Contains(out, "principal: bot") || !strings.Contains(out, "note: "+providerPermissionWarning) {
		t.Errorf("error = %v, stdout:\n%s", err, out)
	}
	if strings.Contains(out, trackerTestSecret) {
		t.Errorf("stdout holds the token:\n%s", out)
	}
	if n := g.count("POST /repos/o/r/issues"); n != 0 {
		t.Errorf("the check created %d issues", n)
	}
}

func TestTrackerCheckErrorHidesTheGitHubToken(t *testing.T) {
	c, _ := providerGitHubConfig(t, map[string]int{"GET /user": http.StatusUnauthorized})
	out, err := runTrackerCheck(t, c, false)
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") || strings.Contains(err.Error()+out, trackerTestSecret) {
		t.Errorf("error = %v, stdout:\n%s", err, out)
	}
}

// providerReport runs --report for two failed steps, with the token in the run log, and returns
// stderr and the receipt's record.
func providerReport(t *testing.T, c *config.Config) (string, string) {
	t.Helper()
	records := stubRecordTracker(t, nil)
	run := failedTrackerRun(c.FileDir())
	stubTrackerRun(t, run, "the step printed "+trackerTestSecret+"\n", nil)
	stderr := runCIReporter(t, c, reportSend, "full", &run, false)
	if run.Status != "failed" || len(*records) != 1 {
		t.Fatalf("status = %q, records = %+v, stderr:\n%s", run.Status, *records, stderr)
	}
	receipt, err := json.Marshal((*records)[0])
	if err != nil {
		t.Fatal(err)
	}
	output, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stderr+string(receipt)+string(output), trackerTestSecret) {
		t.Errorf("the token is in an output:\n%s\n%s\n%s", stderr, receipt, output)
	}
	return stderr, string(receipt)
}

func TestCIReportWarnsWithoutGitHubPermissions(t *testing.T) {
	c, g := providerGitHubConfig(t, nil)
	stderr, receipt := providerReport(t, c)
	if !strings.Contains(stderr, "tracker: warning: "+providerPermissionWarning) {
		t.Errorf("stderr:\n%s", stderr)
	}
	for n := 1; n <= 2; n++ {
		if link := fmt.Sprintf("https://github.com/o/r/issues/%d", n); !strings.Contains(stderr, link) || !strings.Contains(receipt, link) {
			t.Errorf("%s is missing, receipt: %s, stderr:\n%s", link, receipt, stderr)
		}
	}
	if n := g.count("POST /repos/o/r/issues"); n != 2 {
		t.Errorf("%d creates, want 2", n)
	}
}

func TestCIReportErrorHidesTheGitHubToken(t *testing.T) {
	const create = "POST /repos/o/r/issues"
	c, g := providerGitHubConfig(t, map[string]int{create: http.StatusUnprocessableEntity})
	stderr, receipt := providerReport(t, c)
	if !strings.Contains(stderr, "HTTP 422") || !strings.Contains(receipt, "HTTP 422") {
		t.Errorf("receipt: %s, stderr:\n%s", receipt, stderr)
	}
	if n := g.count(create); n != 2 {
		t.Errorf("%d creates, want one for each item", n)
	}
}

// The argv goes through the config and the real process runner. A shell anywhere on the way
// would expand it, or create the file named expanded.
func TestCommandTrackerPassesArgvLiterally(t *testing.T) {
	if !procgroup.Supported {
		t.Skip("the command is a POSIX shell script")
	}
	const (
		literal     = `$(touch expanded); a | b > expanded && "q" 'x' * ~ $HOME`
		id          = "$(touch${IFS}expanded);a|b&*`c`"
		fingerprint = "v1-0123"
		script      = `cat >/dev/null
printf '%s\n' "$@" >argv
printf '{"protocol":"dva.tracker/v1","items":[{"id":"%s","state":"open","fingerprint":"%s"}]}' "$2" "$3"
`
	)
	dir := t.TempDir()
	path := filepath.Join(dir, "tracker.sh")
	text := fmt.Sprintf("tracker:\n  project_key: sample-api\n  provider: command\n  command:\n    timeout: 10s\n"+
		"    check: [/bin/sh, %[1]q]\n    find: [/bin/sh, %[1]q]\n    create: [/bin/sh, %[1]q]\n    comment: [/bin/sh, %[1]q]\n"+
		"    status: [/bin/sh, %[1]q, %[2]q, \"{id}\", \"{fingerprint}\"]\n", path, literal)
	for name, data := range map[string]string{"tracker.sh": script, "dva.yml": text} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	client, err := openTracker(c, tracker.NewRedactor(nil, tracker.Paths{}, false))
	if err != nil {
		t.Fatal(err)
	}
	item, err := client.Status(t.Context(), tracker.Item{ProjectKey: "sample-api", Fingerprint: fingerprint}, id)
	if err != nil || item.ID != id {
		t.Fatalf("item = %+v, %v", item, err)
	}
	if got, want := readFake(t, dir, "argv"), literal+"\n"+id+"\n"+fingerprint+"\n"; got != want {
		t.Errorf("argv = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "expanded")); !os.IsNotExist(err) {
		t.Errorf("a shell ran an argument: %v", err)
	}
}
