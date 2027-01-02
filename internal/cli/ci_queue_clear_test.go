//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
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
		{"no\n", ""}, {"ㅜ\n", ""}, {"\n", ""}, {"yes please\n", ""}, {"YeS\r\n", "changed=1"},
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

func TestQueueClearReply(t *testing.T) {
	for _, answer := range []string{"Y", "y", "YES", "  yEs \r\n", "ㅛ", "ㅛㄷㄴ", "ㅛㄸㄴ", "예", "네"} {
		if err := queueClearReply(answer); err != nil {
			t.Errorf("expected confirmation for %q: %v", answer, err)
		}
	}
	for _, answer := range []string{"N", "n", "NO", " nO ", "ㅜ", "ㅜㅐ", "ㅜㅒ", "아니오", "아니요", "", "  "} {
		if err := queueClearReply(answer); err == nil || !strings.Contains(err.Error(), "declined") {
			t.Errorf("expected decline for %q: %v", answer, err)
		}
	}
	for _, answer := range []string{"yeah", "yes no", "y!", "1", "CLEAR pending 1 abcd"} {
		if err := queueClearReply(answer); err == nil {
			t.Errorf("accepted ambiguous reply %q", answer)
		}
	}
}

func TestQueueClearPromptShowsMixedDeletion(t *testing.T) {
	doc := clearDocument{Scope: "all", Repository: "all"}
	doc.Candidates = []string{"a", "b", "c"}
	doc.States = map[string]int{"pending": 1, "pass": 2}
	prompt := queueClearPrompt(doc)
	for _, want := range []string{"Permanently delete pending requests", "cannot be undone", "Requests=3", "pass=2", "pending=1", "[y/N]"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing %q in %q", want, prompt)
		}
	}
}
