//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/output"
)

func TestQueueSuccessorOutput(t *testing.T) {
	ids := []string{"20261205T010201Z-0000000a", "20261205T010202Z-0000000b", "20261205T010203Z-0000000c"}
	root := t.TempDir()
	initGitRepo(t, root)
	var heads []string
	for _, label := range []string{"A", "B", "C"} {
		gitInRepo(t, root, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "--quiet", "--allow-empty", "-m", label)
		heads = append(heads, strings.TrimSpace(gitInRepo(t, root, "rev-parse", "HEAD")))
	}

	for _, tc := range []struct {
		name, state, effective string
		missing                bool
		exit                   int
	}{
		{"pending", cirun.RequestPending, "pending", false, 2},
		{"running", cirun.RequestRunning, "running", false, 2},
		{"pass", cirun.RequestPass, "pass", false, 0},
		{"fail", cirun.RequestFail, "fail", false, 0},
		{"missing receipt", cirun.RequestPass, "unresolved", true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateSummaryClaims(t)
			base := t.TempDir()
			dir := filepath.Join(base, "requests")
			stubQueue(t, func() (cirun.RequestStore, error) { return cirun.RequestStore{Dir: dir}, nil }, cirun.IntakeResult{})
			writeSuccessorChain(t, base, root, ids, heads, tc.state, tc.missing)

			verify := func(t *testing.T, doc map[string]any) {
				t.Helper()
				if doc["request_id"] != ids[0] || doc["state"] != "cancelled" || doc["effective_result"] != tc.effective || doc["satisfied"] != (tc.effective == "pass") {
					t.Fatalf("resolution = %v", doc)
				}
				if want := []any{ids[0], ids[1], ids[2]}; !reflect.DeepEqual(doc["replacement_chain"], want) {
					t.Fatalf("chain = %v", doc["replacement_chain"])
				}
				evidence, _ := doc["evidence"].(map[string]any)
				if tc.missing {
					if doc["resolved_head"] != nil || evidence != nil {
						t.Fatalf("unproven successor reported as resolved: %v", doc)
					}
					return
				}
				if doc["resolved_request_id"] != ids[2] || doc["resolved_head"] != heads[2] {
					t.Fatalf("resolved target = %v", doc)
				}
				if tc.exit != 0 {
					if evidence != nil {
						t.Fatalf("live successor has evidence: %v", evidence)
					}
				} else if evidence["request_id"] != ids[2] {
					t.Fatalf("evidence = %v", evidence)
				}
			}

			for _, query := range []struct {
				name   string
				nested bool
				exit   int
				run    func(*cobra.Command) error
			}{
				{"result", false, tc.exit, func(cmd *cobra.Command) error { return runQueueResult(cmd, ids[0]) }},
				{"show", true, 0, func(cmd *cobra.Command) error { return runQueueShow(cmd, ids[0]) }},
				{"explain", true, 0, func(cmd *cobra.Command) error { return runQueueExplain(cmd, ids[0]) }},
			} {
				t.Run(query.name, func(t *testing.T) {
					cmd := queueResultCommand()
					if query.nested {
						cmd = &cobra.Command{Use: "queue"}
					}
					cmd.SetContext(t.Context())
					jsonOutput = true
					output.ResetStdoutDocument()
					var err error
					data := captureStdout(t, func() { err = query.run(cmd) })
					if got := exitCodeOf(t, err); got != query.exit {
						t.Fatalf("exit %d, want %d: %s", got, query.exit, data)
					}
					doc := decodeDocument(t, data)
					if query.nested {
						if doc["state"] != "cancelled" {
							t.Fatalf("original state = %v", doc["state"])
						}
						doc, _ = doc["resolution"].(map[string]any)
					}
					verify(t, doc)

					jsonOutput = false
					var human bytes.Buffer
					cmd.SetOut(&human)
					if got := exitCodeOf(t, query.run(cmd)); got != query.exit {
						t.Fatalf("text exit %d, want %d", got, query.exit)
					}
					wants := []string{
						fmt.Sprintf("request %s: %s via replacement", ids[0], tc.effective),
						"original state cancelled",
						"replacement chain " + strings.Join(ids, " -> "),
					}
					if !tc.missing {
						wants = append(wants, "head "+heads[2])
					}
					if tc.exit == 0 {
						wants = append(wants, "evidence request "+ids[2]+":")
					}
					for _, want := range wants {
						if !strings.Contains(human.String(), want) {
							t.Errorf("text lacks %q:\n%s", want, human.String())
						}
					}
				})
			}

			t.Run("summary", func(t *testing.T) {
				cmd := &cobra.Command{Use: "summary"}
				cmd.SetContext(t.Context())
				jsonOutput = true
				output.ResetStdoutDocument()
				var err error
				data := captureStdout(t, func() { err = runQueueSummary(cmd) })
				if err != nil {
					t.Fatal(err)
				}
				// Both A and B are superseded. C is the direct request.
				if got, want := decodeDocument(t, data)["superseded_effective_results"], map[string]any{tc.effective: 2.0}; !reflect.DeepEqual(got, want) {
					t.Fatalf("effective results = %v, want %v", got, want)
				}
			})
		})
	}
}

// writeSuccessorChain stores A and B as superseded and C in state. The
// receipt binds only C; missing leaves C without that file.
func writeSuccessorChain(t *testing.T, base, root string, ids, heads []string, state string, missing bool) {
	t.Helper()
	dir := filepath.Join(base, "requests")
	var joins uint64
	at := time.Now().UTC().Add(-time.Hour)
	for i, id := range ids {
		rec := cirun.QueueRequestRecord{Version: 1, ID: id, Key: "key-" + id, UID: os.Getuid(), Profile: "full",
			Root: root, Top: root, RelPath: ".", CommonDir: filepath.Join(root, ".git"), ObjectFormat: "sha1", Head: heads[i],
			QueueIntent: cirun.QueueIntent{QueuePurpose: "optional"}, QueuePolicy: "latest-pending",
			SupersedeBranch: "refs/heads/task", LiveJoins: &joins, RequestedAt: at.Add(time.Duration(i) * time.Minute)}
		if i < len(ids)-1 {
			rec.State, rec.Reason, rec.SupersededBy = cirun.RequestCancelled, "superseded", ids[i+1]
			rec.FinishedAt = at.Add(time.Duration(i+1) * time.Minute)
			writeStoreRecord(t, dir, rec)
			continue
		}
		rec.State = state
		if state == cirun.RequestPass || state == cirun.RequestFail {
			rec.Attempts, rec.FinishedAt = 1, at.Add(10*time.Minute)
			rec.Receipt = filepath.Join(base, "ci", strings.Repeat("d", 32)+".json")
			if !missing {
				writeSuccessorReceipt(t, rec)
			}
		}
		writeStoreRecord(t, dir, rec)
	}
}

func writeSuccessorReceipt(t *testing.T, rec cirun.QueueRequestRecord) {
	t.Helper()
	passed := rec.State == cirun.RequestPass
	status := "failed"
	if passed {
		status = "succeeded"
	}
	report := cirun.Report{ID: strings.TrimSuffix(filepath.Base(rec.Receipt), ".json"), Status: status, Profile: rec.Profile,
		Contract: config.StandardCIContract, ContractRevision: config.StandardCIContractRevision, Scope: "full", Entrypoint: rec.Profile,
		Satisfied: &passed, Steps: []cirun.StepReport{{Status: status}},
		Request: &cirun.RequestObservation{ID: rec.ID, Root: rec.Root, Head: rec.Head, Base: rec.Base, Attempt: rec.Attempts}}
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Dir(rec.Receipt), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rec.Receipt, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
