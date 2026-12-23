package cirun

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/outrelay"
)

// stepStall accepts output until a step's own line arrives, then blocks.
type stepStall struct {
	bytes.Buffer
	stalled, release chan struct{}
}

func (c *stepStall) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte("STEP-OUTPUT")) {
		close(c.stalled)
		<-c.release
	}
	return c.Buffer.Write(p)
}

// The console is released only after Run returns. Without the relay Run would
// never return here: exec waits for a copier blocked in the console write even
// after WaitDelay, and only then reports exec.ErrWaitDelay for the passing step.
func TestRelayedConsoleStallKeepsPassingRun(t *testing.T) {
	state := t.TempDir()
	console := &stepStall{stalled: make(chan struct{}), release: make(chan struct{})}
	relay := outrelay.New(console)
	p := profile(
		config.CIStep{Name: "one", Run: "echo STEP-OUTPUT"},
		config.CIStep{Name: "two", Run: "true", DependsOn: []string{"one"}},
	)
	p.Timeout = "1m"
	// Run must return while the console still accepts nothing.
	r, err := Run(context.Background(), Options{
		Root: t.TempDir(), ProfileName: "console", StateDir: state, lockDirectory: state, Output: relay, Profile: p,
	})
	<-console.stalled
	close(console.release)
	if finishErr := relay.Finish(); finishErr != nil {
		t.Fatal(finishErr)
	}
	if err != nil || r.Status != "succeeded" {
		t.Fatalf("stalled console changed the run: %+v %v", r, err)
	}
	if !strings.Contains(console.String(), "STEP-OUTPUT") {
		t.Fatalf("console lost step output: %q", console.String())
	}
}

// A descendant that keeps the output pipe open after the step's leader exits is
// a real failure and stays one behind the relay.
func TestDescendantHoldingOutputPipeStillFailsStep(t *testing.T) {
	state := t.TempDir()
	relay := outrelay.New(&bytes.Buffer{})
	p := profile(config.CIStep{Name: "leak", Run: "sleep 20 & echo LEADER-DONE"})
	p.Timeout = "1m"
	r, err := Run(context.Background(), Options{
		Root: t.TempDir(), ProfileName: "console", StateDir: state, lockDirectory: state, Output: relay, Profile: p,
	})
	if finishErr := relay.Finish(); finishErr != nil {
		t.Fatal(finishErr)
	}
	if !errors.Is(err, exec.ErrWaitDelay) || r.Status != "failed" {
		t.Fatalf("retained pipe was accepted: %+v %v", r, err)
	}
}
