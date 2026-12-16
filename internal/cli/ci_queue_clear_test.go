//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestQueueClearManualOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "requests")
	s := cirun.RequestStore{Dir: dir}
	writeStoreRecord(t, dir, cirun.QueueRequestRecord{Version: 1, ID: testRequestID, UID: os.Getuid(), State: cirun.RequestPending, RequestedAt: time.Now().UTC()})
	stubQueue(t, func() (cirun.RequestStore, error) { return s, nil }, cirun.IntakeResult{})
	jsonOutput = false
	oldTTY, oldDry := bridgeOpenTTY, dryRun
	t.Cleanup(func() { bridgeOpenTTY, dryRun = oldTTY, oldDry })
	dryRun = false
	bridgeOpenTTY = func() (*os.File, error) { t.Fatal("unexpected terminal access"); return nil, os.ErrInvalid }
	run := func(want string, args ...string) {
		t.Helper()
		cmd := queueClearCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(append([]string{"--all-repositories"}, args...))
		err := cmd.Execute()
		if want == "" && err == nil || want != "" && (err != nil || !strings.Contains(out.String(), want)) {
			t.Fatalf("%v: %v %s", args, err, out.String())
		}
	}
	run("candidates=1")
	run("candidates=0", "--scope", "finished", "--plan")
	run("", "--scope", "invalid")
	run("", "--apply", "--plan")
	run("", "--plan=false")
	run("", "--apply", "yes")
	for _, name := range append(append([]string{"PIPECHAIN_BUILD_ID"}, bridgeAgentEnvVars...), clearAutomationEnv...) {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	dryRun = true
	run("", "--apply")
	dryRun = false
	for _, name := range []string{"AI_AGENT", "CI", "CODEX_THREAD_ID", "PIPECHAIN_BUILD_ID"} {
		t.Setenv(name, "1")
		run("", "--apply")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	bridgeOpenTTY = func() (*os.File, error) { return nil, os.ErrNotExist }
	run("", "--apply")
	plan, err := s.ClearQueue(time.Now(), "pending", "all", "")
	if err != nil || len(plan.Candidates) != 1 {
		t.Fatalf("%+v %v", plan, err)
	}
	for _, tc := range []struct{ reply, want string }{
		{"yes\n", ""}, {fmt.Sprintf("CLEAR pending 1 %.12s\n", plan.Digest), "changed=1"},
	} {
		side, peer := ttyPipe(t)
		bridgeOpenTTY = func() (*os.File, error) { return side, nil }
		if _, err := peer.WriteString(tc.reply); err != nil {
			t.Fatal(err)
		}
		run(tc.want, "--apply")
	}
	rec, err := s.Get(testRequestID)
	if err != nil || rec.State != cirun.RequestCancelled {
		t.Fatalf("%+v %v", rec, err)
	}
}
