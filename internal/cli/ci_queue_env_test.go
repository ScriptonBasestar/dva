//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
)

func TestQueueEnvDifferenceOutput(t *testing.T) {
	const keptID = "20261205T010202Z-89abcdef"
	const secret = "private-env-value"
	root := t.TempDir()
	envPath := filepath.Join(root, ".env")
	if err := os.WriteFile(envPath, []byte("TOKEN="+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	record := func(id, head, digest string, age time.Duration) cirun.QueueRequestRecord {
		return cirun.QueueRequestRecord{Version: 1, ID: id, UID: os.Getuid(), Head: strings.Repeat(head, 40), Root: root, Top: root, RelPath: ".",
			CommonDir: filepath.Join(root, ".git"), Profile: "full", QueuePolicy: "latest-pending", SupersedeBranch: "refs/heads/task",
			QueueIntent: cirun.QueueIntent{QueuePurpose: "optional"}, State: cirun.RequestPending, RequestedAt: now.Add(-age),
			EnvFiles: []cirun.RequestEnvFile{{Location: ".env", Path: envPath, Present: true, Digest: strings.Repeat(digest, 64)}}}
	}
	kept, rec := record(keptID, "a", "1", time.Minute), record(testRequestID, "b", "2", 0)
	dir := filepath.Join(t.TempDir(), "requests")
	stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil },
		cirun.IntakeResult{Intake: cirun.IntakeRecorded, Record: &rec, State: rec.State, EnvDifferences: map[string][]string{keptID: {".env"}}})
	writeStoreRecord(t, dir, kept)
	writeStoreRecord(t, dir, rec)
	cmd := queueFlags(t, "--queue")
	cmd.SetContext(t.Context())
	query := &cobra.Command{Use: "queue"}
	want := map[string]any{keptID: []any{".env"}}
	for name, run := range map[string]func() error{
		"intake":  func() error { return runQueueIntake(cmd, []string{"full"}) },
		"explain": func() error { return runQueueExplain(query, testRequestID) },
	} {
		output.ResetStdoutDocument()
		var err error
		data := captureStdout(t, func() { err = run() })
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := decodeDocument(t, data)["retained_env_differences"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s retained_env_differences = %#v, want %#v", name, got, want)
		}
		if strings.Contains(data, secret) {
			t.Errorf("%s JSON exposes the env value: %s", name, data)
		}
	}

	jsonOutput = false
	for name, run := range map[string]func(*cobra.Command) error{
		"intake":  func(*cobra.Command) error { return runQueueIntake(cmd, []string{"full"}) },
		"explain": func(c *cobra.Command) error { return runQueueExplain(c, testRequestID) },
	} {
		var human bytes.Buffer
		cmd.SetOut(&human)
		query.SetOut(&human)
		if err := run(query); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if line := "retained requests with different env files: map[" + keptID + ":[.env]]"; !strings.Contains(human.String(), line) {
			t.Errorf("%s text lacks %q:\n%s", name, line, human.String())
		}
		if strings.Contains(human.String(), secret) {
			t.Errorf("%s text exposes the env value:\n%s", name, human.String())
		}
	}
}
