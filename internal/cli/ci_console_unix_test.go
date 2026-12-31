//go:build darwin || linux || freebsd || netbsd || openbsd

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/cirun"
)

const closedConsoleHelperEnv = "DVA_CLOSED_CONSOLE_HELPER"

// closedConsoleHelper runs the real entry point with a stand-in run: a real one
// takes its locks in the host state directory, which no environment can move.
// The stand-in creates the file named by the helper variable once it settled.
func closedConsoleHelper(settledPath string) {
	settle := func(out io.Writer) error {
		_, err := out.Write([]byte("step output\n"))
		return errors.Join(err, os.WriteFile(settledPath, nil, 0o600))
	}
	runCI = func(_ context.Context, opts cirun.Options) (cirun.Report, error) {
		if err := settle(opts.Output); err != nil {
			return cirun.Report{}, err
		}
		if opts.ProfileName == "dev" {
			return cirun.Report{ID: "fixture", Status: "failed"}, errors.New("step check failed")
		}
		return cirun.Report{ID: "fixture", Status: "succeeded"}, nil
	}
	queueDrain = func(_ context.Context, opts cirun.DrainOptions) cirun.DrainDocument {
		if err := settle(opts.Output); err != nil {
			return cirun.DrainDocument{State: cirun.DrainStoreError, Detail: err.Error(), ExitCode: 5}
		}
		return cirun.DrainDocument{State: cirun.DrainIdle}
	}
	os.Args = append([]string{"dva"}, os.Args[3:]...)
	Execute()
	os.Exit(0)
}

// Go ends a process that writes to a closed pipe on descriptor 1 or 2 only, so
// these cases need a child process whose own stdout or stderr is that pipe.
func TestCISurvivesAClosedConsolePipe(t *testing.T) {
	if settled := os.Getenv(closedConsoleHelperEnv); settled != "" {
		closedConsoleHelper(settled)
	}
	for _, tc := range []struct {
		name                       string
		args                       []string
		closedStdout, closedStderr bool
		exitCode                   int
		stderr                     []string
	}{
		{name: "stdout", args: []string{"ci", "commit"}, closedStdout: true, exitCode: 1,
			stderr: []string{"write ci console output", "broken pipe"}},
		// The error Execute prints last meets the closed pipe too.
		{name: "stdout and stderr", args: []string{"ci", "commit"}, closedStdout: true, closedStderr: true, exitCode: 1},
		{name: "json document keeps the run error", args: []string{"ci", "dev", "--json"}, closedStdout: true, exitCode: 1,
			stderr: []string{"step output", "step check failed", "broken pipe"}},
		{name: "queue drain", args: []string{"ci", "queue", "drain", "--json"}, closedStderr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			profile := ":\n      steps:\n        - name: check\n          run: \"true\"\n"
			if err := os.WriteFile(filepath.Join(dir, "dva.yml"), []byte("ci:\n  profiles:\n    commit"+profile+"    dev"+profile), 0o600); err != nil {
				t.Fatal(err)
			}
			reader, closed, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = closed.Close() }()
			if err := reader.Close(); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestCISurvivesAClosedConsolePipe$", "--"}, tc.args...)...)
			cmd.Dir = dir
			settled := filepath.Join(dir, "settled")
			cmd.Env = []string{
				"PATH=" + os.Getenv("PATH"),
				"HOME=" + dir,
				"DVA_FILE=" + filepath.Join(dir, "dva.yml"),
				"GOCOVERDIR=" + t.TempDir(),
				closedConsoleHelperEnv + "=" + settled,
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if tc.closedStdout {
				cmd.Stdout = closed
			}
			if tc.closedStderr {
				cmd.Stderr = closed
			}
			err = cmd.Run()
			// ExitCode is -1 for a process that a signal ended.
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.exitCode {
				t.Fatalf("command ended with %v, want exit code %d; stderr %q", err, tc.exitCode, stderr.String())
			}
			if _, err := os.Stat(settled); err != nil {
				t.Fatalf("the run did not settle: %v", err)
			}
			for _, want := range tc.stderr {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr %q does not contain %q", stderr.String(), want)
				}
			}
			if tc.closedStdout {
				return
			}
			var doc cirun.DrainDocument
			if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
				t.Fatalf("stop document %q: %v", stdout.String(), err)
			}
			if doc.State != cirun.DrainIdle || !strings.Contains(doc.Detail, "write drain console output") {
				t.Fatalf("stop document = %+v", doc)
			}
		})
	}
}
