package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/ScriptonBasestar/dva/internal/cirun"
	"github.com/ScriptonBasestar/dva/internal/config"
)

type stalledConsole struct {
	bytes.Buffer
	release chan struct{}
}

func (c *stalledConsole) Write(p []byte) (int, error) {
	<-c.release
	return c.Buffer.Write(p)
}

type brokenConsole struct{ err error }

func (c brokenConsole) Write([]byte) (int, error) { return 0, c.err }

// consoleCI prepares ciCmd to run a profile through the runCI seam.
func consoleCI(t *testing.T, run func(context.Context, cirun.Options) (cirun.Report, error)) {
	t.Helper()
	t.Setenv(config.CIParentRunEnv, "")
	t.Setenv(cirun.FederationEnv, "")
	// Both are read with LookupEnv. A host resource policy would send the
	// profile to the real cirun.RunDirect instead of the seam.
	for _, name := range []string{ciSupervisorEnv, "DVA_RESOURCE_POLICY"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte("ci:\n  profiles:\n    commit:\n      steps:\n        - name: check\n          run: \"true\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	withEnvPolicyGlobals(t, c, false)
	oldRun, oldProject, oldContext := runCI, ciProject, ciCmd.Context()
	if oldContext == nil {
		oldContext = context.Background()
	}
	ran := false
	runCI = func(ctx context.Context, opts cirun.Options) (cirun.Report, error) {
		ran = true
		return run(ctx, opts)
	}
	ciProject = ""
	ciCmd.SetContext(context.Background())
	t.Cleanup(func() {
		runCI, ciProject = oldRun, oldProject
		ciCmd.SetContext(oldContext)
		ciCmd.SetOut(nil)
		if !ran {
			t.Error("the command did not run the profile through the runCI seam")
		}
	})
}

func TestCIRunSettlesBeforeAStalledConsole(t *testing.T) {
	settled := make(chan struct{})
	consoleCI(t, func(_ context.Context, opts cirun.Options) (cirun.Report, error) {
		_, err := opts.Output.Write([]byte("step output\n"))
		close(settled)
		return cirun.Report{ID: "fixture", Status: "succeeded"}, err
	})
	console := &stalledConsole{release: make(chan struct{})}
	ciCmd.SetOut(console)
	done := make(chan error, 1)
	go func() { done <- ciCmd.RunE(ciCmd, []string{"commit"}) }()
	select {
	case <-settled:
	case err := <-done:
		t.Fatalf("command ended without running the profile: %v", err)
	case <-time.After(30 * time.Second):
		t.Error("the run waited for the console")
	}
	close(console.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := console.String(); !strings.HasPrefix(got, "step output\nCI fixture: succeeded") {
		t.Fatalf("console output %q", got)
	}
}

func TestCIConsoleErrorFailsTheCommandNotTheRun(t *testing.T) {
	broken := errors.New("console gone")
	var writeErr error
	consoleCI(t, func(_ context.Context, opts cirun.Options) (cirun.Report, error) {
		_, writeErr = opts.Output.Write([]byte("step output\n"))
		return cirun.Report{Status: "succeeded"}, nil
	})
	ciCmd.SetOut(brokenConsole{broken})
	if err := ciCmd.RunE(ciCmd, []string{"commit"}); !errors.Is(err, broken) {
		t.Fatalf("command error = %v, want the console error", err)
	}
	if writeErr != nil {
		t.Fatalf("the run saw the console error: %v", writeErr)
	}
}

func TestQueueDrainKeepsItsExitCodeWhenTheConsoleFails(t *testing.T) {
	oldDrain, oldJSON := queueDrain, jsonOutput
	t.Cleanup(func() { queueDrain, jsonOutput = oldDrain, oldJSON })
	jsonOutput = false
	queueDrain = func(_ context.Context, opts cirun.DrainOptions) cirun.DrainDocument {
		if _, err := opts.Output.Write([]byte("step output\n")); err != nil {
			t.Errorf("the drain saw the console error: %v", err)
		}
		return cirun.DrainDocument{State: cirun.DrainIdle}
	}
	cmd := &cobra.Command{}
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(brokenConsole{errors.New("console gone")})
	cmd.SetContext(context.Background())
	if err := runQueueDrain(cmd); err != nil {
		t.Fatalf("console error changed the drain's exit: %v", err)
	}
	if !strings.Contains(out.String(), "console gone") {
		t.Fatalf("console error is not in the document: %q", out.String())
	}
}
