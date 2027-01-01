package cli

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// The check goes through the config to the adapter: base_url, a ca_file beside dva.yml and the
// token variable.
func TestTrackerCheckThroughGitLab(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.EscapedPath() {
		case "/api/v4/user":
			_, _ = w.Write([]byte(`{"id":5,"username":"bot"}`))
		case "/api/v4/projects/group%2Fsample":
			_, _ = w.Write([]byte(`{"permissions":{"project_access":{"access_level":30}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("DVA_TEST_TRACKER_TOKEN", trackerTestSecret)
	dir := t.TempDir()
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	text := "tracker:\n  project_key: sample-api\n  provider: gitlab\n  gitlab:\n    base_url: " + server.URL +
		"\n    project: group/sample\n    token_env: DVA_TEST_TRACKER_TOKEN\n    ca_file: ca.pem\n"
	for name, data := range map[string][]byte{"ca.pem": certificate, "dva.yml": []byte(text)} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := config.Load(dir, config.CollectEntryProblems())
	if err != nil {
		t.Fatal(err)
	}
	out, err := runTrackerCheck(t, c, false)
	if err != nil || !strings.Contains(out, "principal: bot") || strings.Contains(out, trackerTestSecret) {
		t.Errorf("error = %v, stdout:\n%s", err, out)
	}
}
