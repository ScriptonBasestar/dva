package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/output"
)

// resourceShareFixture is a private resource state directory and a policy.
func resourceShareFixture(t *testing.T, policy string) (stateDir, policyPath string) {
	t.Helper()
	t.Setenv("DVA_RESOURCE_SUPERVISED", "")
	t.Setenv("DVA_CI_PARENT_RUN", "")
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	stateDir = filepath.Join(dir, "state")
	old := resourceStateDirectory
	resourceStateDirectory = func() (string, error) { return stateDir, nil }
	t.Cleanup(func() { resourceStateDirectory = old })
	policyPath = filepath.Join(dir, "policy.json")
	if err := os.WriteFile(policyPath, []byte(policy), 0600); err != nil {
		t.Fatal(err)
	}
	return stateDir, policyPath
}

const resourceSharePolicy = `{"capacity":4,"max_running":3,"max_heavy":1,"weights":{"heavy":2,"light":1},"aging_interval":"5m","worker_limits":{"heavy":8,"light":8}}`

func runResourceCommand(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := newResourceCommand()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}

// --cpu needs --queue-share and a positive value; both are flag errors that
// start nothing.
func TestResourceRunCPUFlagRules(t *testing.T) {
	stateDir, policy := resourceShareFixture(t, resourceSharePolicy)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"cpu without queue-share", []string{"--cpu", "2"}, "--cpu applies only with --queue-share"},
		{"zero cpu", []string{"--queue-share", "--cpu", "0"}, "--cpu must be a positive integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"run", "--policy", policy, "--class", "light", "--execution-timeout", "2s"}, tc.args...)
			_, _, err := runResourceCommand(t, append(args, "--", "/bin/sh", "-c", "exit 0")...)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
			if _, statErr := os.Stat(stateDir); !os.IsNotExist(statErr) {
				t.Fatalf("a refused flag touched resource state: %v", statErr)
			}
		})
	}
}

// A queue job larger than a share exits 2 (exceeds_queue_share) before
// admission, the report file or the child, and names the limit.
func TestResourceRunQueueShareTooLargeExits2(t *testing.T) {
	for _, tc := range []struct {
		name, policy, class, cpu, limit string
	}{
		{"cores", resourceSharePolicy, "light", "1048576", "cores"},
		// capacity 3: point share 1, below the heavy weight 2.
		{"points", strings.Replace(resourceSharePolicy, `"capacity":4`, `"capacity":3`, 1), "heavy", "1", "points"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stateDir, policy := resourceShareFixture(t, tc.policy)
			report := filepath.Join(t.TempDir(), "report.json")
			marker := filepath.Join(t.TempDir(), "ran")
			_, stderr, err := runResourceCommand(t, "run", "--policy", policy, "--class", tc.class, "--execution-timeout", "2s",
				"--report-file", report, "--queue-share", "--cpu", tc.cpu, "--", "/bin/sh", "-c", "touch "+marker)
			var exit *resourceChildExit
			if !errors.As(err, &exit) || exit.code != 2 {
				t.Fatalf("error = %v, want exit 2", err)
			}
			if !strings.Contains(stderr, "exceeds_queue_share") || !strings.Contains(stderr, tc.limit) {
				t.Fatalf("stderr %q does not name exceeds_queue_share and %s", stderr, tc.limit)
			}
			for _, path := range []string{stateDir, report, marker} {
				if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
					t.Fatalf("%s exists after the refusal: %v", path, statErr)
				}
			}
		})
	}
}

func TestResourceRunQueueShareTooLargeJSONEnvelope(t *testing.T) {
	_, policy := resourceShareFixture(t, resourceSharePolicy)
	old := jsonOutput
	jsonOutput = true
	t.Cleanup(func() { jsonOutput = old })
	output.ResetStdoutDocument()
	t.Cleanup(output.ResetStdoutDocument)
	var err error
	data := captureStdout(t, func() {
		_, _, err = runResourceCommand(t, "run", "--policy", policy, "--class", "light", "--execution-timeout", "2s",
			"--queue-share", "--cpu", "1048576", "--", "/bin/sh", "-c", "exit 0")
	})
	var exit *resourceChildExit
	if !errors.As(err, &exit) || exit.code != 2 {
		t.Fatalf("error = %v, want exit 2", err)
	}
	var doc struct {
		Error struct {
			Message  string `json:"message"`
			ExitCode int    `json:"exit_code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(data), &doc); err != nil || doc.Error.ExitCode != 2 || !strings.HasPrefix(doc.Error.Message, "exceeds_queue_share: ") {
		t.Fatalf("envelope %q: %v", data, err)
	}
}

// A queue-share lease caps the child's workers at min(worker_limits, cores).
func TestResourceRunQueueShareCapsWorkersAtCores(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native resource admission not available")
	}
	_, policy := resourceShareFixture(t, resourceSharePolicy)
	t.Setenv("PYTEST_MAX_WORKERS", "")
	stdout, stderr, err := runResourceCommand(t, "run", "--policy", policy, "--class", "light", "--execution-timeout", "5s",
		"--queue-share", "--", "/bin/sh", "-c", `printf %s "$PYTEST_MAX_WORKERS"`)
	if err != nil {
		t.Fatalf("queue-share run: %v (stderr %s)", err, stderr)
	}
	if stdout != "1" {
		t.Fatalf("PYTEST_MAX_WORKERS = %q, want the light default of 1 core", stdout)
	}
}

// `dva resource run` inside a lease stays refused, --queue-share or not.
func TestResourceRunNestedStaysRefused(t *testing.T) {
	_, policy := resourceShareFixture(t, resourceSharePolicy)
	t.Setenv("DVA_RESOURCE_SUPERVISED", "1")
	for _, extra := range [][]string{nil, {"--queue-share"}} {
		args := append([]string{"run", "--policy", policy, "--class", "light", "--execution-timeout", "2s"}, extra...)
		_, _, err := runResourceCommand(t, append(args, "--", "/bin/sh", "-c", "exit 0")...)
		if err == nil || err.Error() != "nested resource admission is unsupported" {
			t.Fatalf("%v: error = %v", extra, err)
		}
	}
}

func TestResourceRunBackgroundHeavyChild(t *testing.T) {
	_, policy := resourceShareFixture(t, strings.Replace(resourceSharePolicy, `"heavy":8`, `"heavy":8,"background_heavy":2`, 1))
	t.Setenv("CARGO_BUILD_JOBS", "12")
	for _, tc := range []struct{ priority, want string }{{"background", "2"}, {"interactive", "8"}} {
		_, stderr, err := runResourceCommand(t, "run", "--policy", policy, "--class", "heavy", "--priority", tc.priority, "--execution-timeout", "5s", "--", "/bin/sh", "-c", `test "$CARGO_BUILD_JOBS" = "$1"`, "sh", tc.want)
		if err != nil {
			t.Fatalf("%s: %v %s", tc.priority, err, stderr)
		}
	}
}
