//go:build darwin || linux

package exec

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func bounded(script string, args ...string) BoundedCommand {
	return BoundedCommand{
		Argv: append([]string{"/bin/sh", "-c", script, "sh"}, args...), Env: []string{"PATH=/usr/bin:/bin"},
		MaxStdout: 1 << 10, StderrTail: 1 << 10,
	}
}

func TestRunBoundedReturnsExitStatusAndOutput(t *testing.T) {
	c := bounded(`cat; echo problem >&2; exit 3`)
	c.Stdin = []byte("request")
	result, err := RunBounded(t.Context(), c)
	if err != nil || result.ExitCode != 3 || string(result.Stdout) != "request" || string(result.Stderr) != "problem\n" {
		t.Errorf("result = %+v, error = %v", result, err)
	}
}

func TestRunBoundedGivesTheChildOnlyItsEnv(t *testing.T) {
	t.Setenv("DVA_TEST_INHERITED", "yes")
	t.Setenv("DVA_DEADLINE", "")
	c := bounded(`echo "${DVA_TEST_INHERITED-unset} ${DVA_DEADLINE-unset}"`)
	c.Env = nil
	if result, err := RunBounded(t.Context(), c); err != nil || string(result.Stdout) != "unset unset\n" {
		t.Errorf("stdout = %q, error = %v", result.Stdout, err)
	}
}

func TestRunBoundedEndsTheGroup(t *testing.T) {
	for name, test := range map[string]struct {
		script string
		cut    bool
	}{
		"timeout":  {`sleep 300 & echo $! >"$1"; wait`, false},
		"overflow": {`sleep 300 & echo $! >"$1"; while :; do printf '%0100d' 0; done`, true},
	} {
		t.Run(name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			var result BoundedResult
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				result, err = RunBounded(ctx, bounded(test.script, pidFile))
			}()
			pid := readPid(t, pidFile)
			if !test.cut {
				cancel()
			}
			<-done
			if test.cut != result.StdoutCut || test.cut != (err == nil) {
				t.Errorf("cut = %t, error = %v", result.StdoutCut, err)
			}
			if !test.cut && !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v", err)
			}
			waitGone(t, pid)
		})
	}
}

func TestRunBoundedKeepsTheEndOfStderr(t *testing.T) {
	result, err := RunBounded(t.Context(), bounded(`i=0; while [ $i -lt 100 ]; do printf '%0100d\n' $i >&2; i=$((i+1)); done; echo end >&2`))
	if err != nil || !result.StderrCut || len(result.Stderr) != 1<<10 || !strings.HasSuffix(string(result.Stderr), "99\nend\n") {
		t.Errorf("cut = %t, length = %d, error = %v", result.StderrCut, len(result.Stderr), err)
	}
}
