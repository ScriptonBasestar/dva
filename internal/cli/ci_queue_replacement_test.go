//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/output"
)

func TestQueueReplacementAndSourceOutput(t *testing.T) {
	joins := uint64(0)
	base := cirun.QueueRequestRecord{Version: 1, ID: testRequestID, UID: os.Getuid(), Head: strings.Repeat("a", 40), Top: "/r", RelPath: ".",
		QueueIntent: cirun.QueueIntent{QueuePurpose: "optional"}, LiveJoins: &joins, State: cirun.RequestPending, RequestedAt: time.Now().UTC()}
	target := base
	target.SupersedeBranch = "refs/remotes/origin/develop"
	target.Submissions = []cirun.QueueSubmission{{Outcome: "recorded", SourceBranch: "develop", SourceBranchFrom: "queue_target"}}
	off := base
	off.ReplacementOff = "target_ref_missing"
	for _, tc := range []struct {
		name string
		rec  cirun.QueueRequestRecord
		want map[string]any
		from any
		text []string
	}{
		{"target", target, map[string]any{"enabled": true, "group": "target", "name": "origin/develop"}, "queue_target",
			[]string{"replacement on: target origin/develop", "source branch develop from queue_target"}},
		{"off", off, map[string]any{"enabled": false, "reason": "target_ref_missing"}, nil,
			[]string{"replacement off: target_ref_missing (", "run git fetch", "source branch unknown"}},
		{"old record", base, map[string]any{"enabled": false, "reason": "unknown"}, nil,
			[]string{"replacement off: unknown (", "source branch unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "requests")
			rec := tc.rec
			stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil },
				cirun.IntakeResult{Intake: cirun.IntakeRecorded, Record: &rec, State: rec.State})
			writeStoreRecord(t, dir, rec)
			cmd := queueFlags(t, "--queue")
			cmd.SetContext(t.Context())
			query := &cobra.Command{Use: "queue"}
			for name, run := range map[string]func() error{
				"intake":  func() error { return runQueueIntake(cmd, []string{"full"}) },
				"show":    func() error { return runQueueShow(query, testRequestID) },
				"explain": func() error { return runQueueExplain(query, testRequestID) },
			} {
				jsonOutput = true
				output.ResetStdoutDocument()
				var err error
				data := captureStdout(t, func() { err = run() })
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				doc := decodeDocument(t, data)
				got, _ := doc["replacement"].(map[string]any)
				for k, v := range tc.want {
					if got[k] != v {
						t.Errorf("%s replacement.%s = %#v, want %#v in %s", name, k, got[k], v, data)
					}
				}
				if name != "intake" && doc["source_branch_from"] != tc.from {
					t.Errorf("%s source_branch_from = %#v in %s", name, doc["source_branch_from"], data)
				}
			}

			jsonOutput = false
			for name, run := range map[string]func(string, *cobra.Command) error{
				"show":    func(id string, c *cobra.Command) error { return runQueueShow(c, id) },
				"explain": func(id string, c *cobra.Command) error { return runQueueExplain(c, id) },
			} {
				var human bytes.Buffer
				query.SetOut(&human)
				if err := run(testRequestID, query); err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				for _, want := range tc.text {
					if !strings.Contains(human.String(), want) {
						t.Errorf("%s text lacks %q:\n%s", name, want, human.String())
					}
				}
			}
			if line := requestLine(requestFieldsFor(cirun.IntakeResult{Intake: cirun.IntakeRecorded, Record: &rec, State: rec.State})); !strings.Contains(line, tc.text[0]) {
				t.Errorf("intake line %q lacks %q", line, tc.text[0])
			}
		})
	}
}
