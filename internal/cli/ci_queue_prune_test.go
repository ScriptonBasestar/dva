//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

func TestQueuePrunePreviewAndReport(t *testing.T) {
	stubQueue(t, nil, cirun.IntakeResult{})
	jsonOutput = false
	for _, args := range [][]string{nil, {"--plan"}, {"--report", strings.Repeat("a", 64)}} {
		cmd := queuePruneCommand()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetArgs(append([]string{}, args...))
		if err := cmd.Execute(); err != nil || !strings.Contains(out.String(), "cancelled=[]") {
			t.Fatalf("%v: %v %s", args, err, out.String())
		}
	}
}

func TestQueuePruneReportsStoreFailure(t *testing.T) {
	stubQueue(t, func() (cirun.RequestStore, error) {
		return cirun.RequestStore{}, errors.New("store lock unavailable")
	}, cirun.IntakeResult{})
	jsonOutput = false
	cmd := queuePruneCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	if code := exitCodeOf(t, runQueuePrune(cmd, 24*time.Hour, "", "")); code != 5 || !strings.Contains(out.String(), "store_error store lock unavailable") {
		t.Fatalf("code=%d, output=%s", code, out.String())
	}
}

func TestQueuePruneInvalidOptionsNeverOpenStore(t *testing.T) {
	stubQueue(t, func() (cirun.RequestStore, error) { t.Fatal("opened store"); return cirun.RequestStore{}, nil }, cirun.IntakeResult{})
	d := strings.Repeat("a", 64)
	for _, args := range [][]string{{"--apply="}, {"--apply", "oops"}, {"--report="}, {"--older-than", "1h"}, {"--plan", "--apply", d}, {"--report", d, "--apply", d}, {"--report", d, "--older-than", "48h"}, {"--plan=false"}} {
		cmd := queuePruneCommand()
		cmd.SilenceErrors, cmd.SilenceUsage = true, true
		cmd.SetArgs(args)
		if cmd.Execute() == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	old := dryRun
	t.Cleanup(func() { dryRun = old })
	dryRun = true
	cmd := queuePruneCommand()
	cmd.SetArgs([]string{"--apply", d})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	if cmd.Execute() == nil {
		t.Fatal("accepted --apply in dry run")
	}
}
