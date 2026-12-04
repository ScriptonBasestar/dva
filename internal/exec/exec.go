package exec

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// ExecReplace replaces the current process with the given command.
// Equivalent to Ruby's Kernel.exec.
func ExecReplace(env *config.Environment, cmd string, args []string, shell bool) error {
	return ExecReplaceInDir(env, "", cmd, args, shell)
}

func ExecReplaceInDir(env *config.Environment, dir, cmd string, args []string, shell bool) error {
	cmdLine := buildCommandLine(env, cmd, args, shell)

	if Debug {
		slog.Debug("exec replacing process", "command", strings.Join(cmdLine, " "))
	}

	return execReplaceArgvInDir(dir, cmdLine, env.EnvSlice())
}

// ExecReplaceArgv preserves already-parsed arguments, without shell or config interpolation.
//
// Under DVA_DEADLINE the process is not replaced: DVA cannot bound a program it has become.
// It supervises the command as a child instead (see Run) and returns *ChildExitError for a
// non-zero exit, which the CLI turns into the exit status syscall.Exec would have left.
// An interactive command (stdin is DVA's controlling terminal) keeps syscall.Exec after an
// expired deadline is refused: it stays in the terminal's foreground group and is not
// deadline-supervised (see Run).
func ExecReplaceArgv(cmdLine, environ []string) error {
	return execReplaceArgvInDir("", cmdLine, environ)
}

func execReplaceArgvInDir(dir string, cmdLine, environ []string) (err error) {
	if len(cmdLine) == 0 {
		return fmt.Errorf("empty command")
	}
	d, err := deadline.Start(time.Now())
	if err != nil {
		return err
	}
	if d != nil && !interactiveStdin(os.Stdin) {
		path := cmdLine[0]
		if dir != "" && strings.ContainsRune(path, os.PathSeparator) && !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		binary, err := exec.LookPath(path)
		if err != nil {
			return fmt.Errorf("command not found: %s", cmdLine[0])
		}
		return replaceSupervised(d, binary, dir, cmdLine, environ)
	}
	if d != nil {
		noteInteractiveBypass()
	}
	if dir != "" {
		// syscall.Exec inherits the process directory. Restore it if replacement
		// fails, using a directory descriptor in case the original path moved.
		caller, err := os.Open(".")
		if err != nil {
			return err
		}
		defer func() { _ = caller.Close() }()
		if err := os.Chdir(dir); err != nil {
			return fmt.Errorf("workdir %q: %w", dir, err)
		}
		defer func() {
			if restoreErr := caller.Chdir(); restoreErr != nil {
				err = errors.Join(err, fmt.Errorf("restore caller working directory: %w", restoreErr))
			}
		}()
	}
	binary, err := exec.LookPath(cmdLine[0])
	if err != nil {
		return fmt.Errorf("command not found: %s", cmdLine[0])
	}
	return replaceProcess(binary, cmdLine, environ)
}

// ReplaceProcessArgv always replaces the process, even under DVA_DEADLINE, after refusing an
// invalid or expired DVA_DEADLINE. Use it only when the replacement target is itself a DVA
// supervisor that honours DVA_DEADLINE from the inherited environment (the CI supervisor
// hand-off), so the deadline is enforced by the process that owns the run.
func ReplaceProcessArgv(cmdLine, environ []string) error {
	if len(cmdLine) == 0 {
		return fmt.Errorf("empty command")
	}
	binary, err := exec.LookPath(cmdLine[0])
	if err != nil {
		return fmt.Errorf("command not found: %s", cmdLine[0])
	}
	if _, err := deadline.Start(time.Now()); err != nil {
		return err
	}
	return replaceProcess(binary, cmdLine, environ)
}

func replaceProcess(binary string, cmdLine, environ []string) error {
	// Test-integrity guard (TASK-144). syscall.Exec replaces the running process image and never
	// returns, so a test that reaches this line in-process is gone the instant syscall.Exec runs:
	// the substituted program's exit status becomes the test binary's, and `go test` reports the
	// package as `ok` whatever it did. That masks the exact regressions a test exists to catch —
	// TASK-091 and TASK-094 each shipped green this way once, three emitted `--- FAIL` lines and
	// all still reported `ok`.
	//
	// The guard sits AFTER LookPath on purpose. Four tests point at a binary exec.LookPath cannot
	// resolve precisely so execution stops at the error above (two in exec_test.go, two in
	// execution_paths_test.go); the guard must not turn their expected "command not found" into a
	// panic. It sits BEFORE syscall.Exec so the process is never actually replaced — under `go test`
	// it refuses unless the caller set DVA_EXEC_REPLACE_OK, the explicit, visible opt-in a
	// child-process test that genuinely needs the replacement would set. The ktl passthrough child
	// (ktl_flag_passthrough_test.go) is the sole legitimate caller today; the opt-in is named so the
	// next one cannot be written silently, and it belongs on a single cmd.Env — exporting it in a
	// shell disables the guard for the whole `go test` run.
	if testing.Testing() && os.Getenv("DVA_EXEC_REPLACE_OK") != "1" {
		panic("dvaexec.ExecReplace reached under `go test` without a subprocess boundary: " +
			"syscall.Exec would replace the test binary and mask every failure recorded so far " +
			"(TASK-144). Run the code under test in a child process, or point it at a binary " +
			"exec.LookPath cannot resolve; set DVA_EXEC_REPLACE_OK=1 only in a child that " +
			"genuinely intends the replacement.")
	}

	return syscall.Exec(binary, cmdLine, environ)
}

// ExecSubprocess runs a command as a subprocess and waits for it.
// Equivalent to Ruby's Kernel.system.
func ExecSubprocess(env *config.Environment, cmd string, args []string, shell bool) error {
	return ExecSubprocessInDir(env, "", cmd, args, shell)
}

// ExecSubprocessInDir runs a command as a subprocess in the given working
// directory and waits for it. An empty dir inherits the current directory.
func ExecSubprocessInDir(env *config.Environment, dir, cmd string, args []string, shell bool) error {
	cmdLine := buildCommandLine(env, cmd, args, shell)

	if Debug {
		slog.Debug("exec subprocess", "dir", dir, "command", strings.Join(cmdLine, " "))
	}

	c := exec.Command(cmdLine[0], cmdLine[1:]...)
	c.Dir = dir
	// Inherit stdin only outside `go test`. GitHub Actions leaves the runner's
	// stdin open without EOF, so a child that reads it (`cat`, docker compose
	// waiting on a compose file, a prompt) blocks until Actions kills the job
	// at ~45m with no logs. Tests that need stdin use their own fixtures.
	if !testing.Testing() {
		c.Stdin = os.Stdin
	}
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	c.Env = env.EnvSlice()

	// Run is c.Run() unless DVA_DEADLINE is set; then the command is bounded by it.
	if err := Run(c); err != nil {
		return fmt.Errorf("command '%s' executed with error: %w", strings.Join(cmdLine, " "), err)
	}
	return nil
}

// ExecSubprocessCaptureInDir runs a command in dir and returns its combined
// stdout+stderr instead of streaming to the terminal. Used for preflight/probe
// commands (e.g. `docker compose config`) whose output should be inspected and
// reformatted into an actionable dva error rather than leaked raw. Interpolation
// and env handling match ExecSubprocessInDir; an empty dir inherits the cwd.
func ExecSubprocessCaptureInDir(env *config.Environment, dir, cmd string, args []string, shell bool) (string, error) {
	return ExecSubprocessCaptureInDirContext(context.Background(), env, dir, cmd, args, shell)
}

// ExecSubprocessCaptureInDirContext is ExecSubprocessCaptureInDir bounded by ctx.
//
// Probes that run *after* a command has already failed need this: a daemon that is
// mid-start can accept the connection and then stall, and an unbounded probe there turns
// a failed command into a hang — a strictly worse outcome than the bare exit status it
// was added to improve on. DockerDaemonReachable bounds itself for exactly this reason;
// a capture probe cannot, because it owns no context of its own.
//
// Cancellation kills the process and surfaces as ctx.Err() on the returned error, so a
// caller that must distinguish "the command answered no" from "the probe ran out of
// time" checks ctx.Err() rather than reading err alone.
func ExecSubprocessCaptureInDirContext(ctx context.Context, env *config.Environment, dir, cmd string, args []string, shell bool) (string, error) {
	cmdLine := buildCommandLine(env, cmd, args, shell)

	if Debug {
		slog.Debug("exec subprocess (capture)", "dir", dir, "command", strings.Join(cmdLine, " "))
	}

	d, err := deadline.Start(time.Now())
	if err != nil {
		return "", err
	}
	// The caller's ctx keeps its own cancellation; supervise owns DVA_DEADLINE so the
	// deadline, not a racing leader-only kill, is what gets reported.
	c := exec.CommandContext(ctx, cmdLine[0], cmdLine[1:]...)
	c.Dir = dir
	c.Env = env.EnvSlice()

	if d != nil {
		return captureSupervised(d, c, true)
	}
	out, err := c.CombinedOutput()
	return string(out), err
}

// ExecSubprocessOutput runs a command and captures output.
func ExecSubprocessOutput(cmd string, args ...string) (string, error) {
	c := exec.Command(cmd, args...)
	d, err := deadline.Start(time.Now())
	if err != nil {
		return "", err
	}
	if d != nil {
		out, err := captureSupervised(d, c, false)
		return strings.TrimSpace(out), err
	}
	out, err := c.Output()
	return strings.TrimSpace(string(out)), err
}

// buildCommandLine constructs the command line with interpolation.
func buildCommandLine(env *config.Environment, cmd string, args []string, shell bool) []string {
	cmd = env.Interpolate(cmd)
	interpolated := make([]string, len(args))
	for i, a := range args {
		interpolated[i] = env.Interpolate(a)
	}

	if shell {
		fullCmd := cmd
		if len(interpolated) > 0 {
			fullCmd = fullCmd + " " + strings.Join(interpolated, " ")
		}
		fullCmd = strings.TrimSpace(fullCmd)
		return []string{"sh", "-c", fullCmd}
	}

	result := make([]string, 0, 1+len(interpolated))
	result = append(result, SplitCommand(cmd)...)
	result = append(result, interpolated...)
	return result
}

// SplitCommand splits a command string respecting quotes.
func SplitCommand(cmd string) []string {
	var parts []string
	var current strings.Builder
	inQuote := false
	quoteChar := byte(0)

	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		if inQuote {
			if ch == quoteChar {
				inQuote = false
			} else {
				current.WriteByte(ch)
			}
		} else if ch == '\'' || ch == '"' {
			inQuote = true
			quoteChar = ch
		} else if ch == ' ' || ch == '\t' {
			if current.Len() > 0 {
				parts = append(parts, current.String())
				current.Reset()
			}
		} else {
			current.WriteByte(ch)
		}
	}
	if current.Len() > 0 {
		parts = append(parts, current.String())
	}
	return parts
}

// ExecSequential runs multiple commands as subprocesses in order.
// Stops and returns an error on first failure.
func ExecSequential(env *config.Environment, cmds []string, shell bool) error {
	return ExecSequentialInDir(env, "", cmds, shell)
}

func ExecSequentialInDir(env *config.Environment, dir string, cmds []string, shell bool) error {
	for _, cmd := range cmds {
		cmd = strings.TrimSpace(cmd)
		if cmd == "" {
			continue
		}
		if err := ExecSubprocessInDir(env, dir, cmd, nil, shell); err != nil {
			return err
		}
	}
	return nil
}

// ExecScriptInline writes the script content to a temporary file and executes it.
// The temporary file is removed after execution.
// If the script does not begin with a shebang (#!), #!/bin/sh is prepended automatically.
func ExecScriptInline(env *config.Environment, script string) error {
	return ExecScriptInlineInDir(env, "", script)
}

func ExecScriptInlineInDir(env *config.Environment, dir, script string) error {
	f, err := os.CreateTemp("", "dva-script-*.sh")
	if err != nil {
		return fmt.Errorf("creating temp script: %w", err)
	}
	// Best-effort cleanup: a failed Remove leaves an orphan under TMPDIR, which the OS
	// reclaims; the caller's error (if any) is the one that matters. TASK-127 / TASK-161.
	defer func() { _ = os.Remove(f.Name()) }()

	// Auto-prepend shebang when absent so the script is always executable
	// regardless of which shell the user happens to be running.
	if !strings.HasPrefix(strings.TrimSpace(script), "#!") {
		script = "#!/bin/sh\n" + script
	}

	if _, err := f.WriteString(script); err != nil {
		// Already returning WriteString's error; Close failure here would only mask it.
		// The successful path below checks Close because a short write can surface there.
		_ = f.Close()
		return fmt.Errorf("writing temp script: %w", err)
	}
	// Checked rather than deferred or dropped: this file is chmod'ed and executed
	// three lines below. A buffered write can surface a short write or ENOSPC only
	// at Close, so ignoring it here means running a truncated script as if it were
	// the whole one — a shell script that stops early is not a script that failed,
	// it is a different script. TASK-127.
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing temp script: %w", err)
	}

	if err := os.Chmod(f.Name(), 0700); err != nil {
		return fmt.Errorf("chmod temp script: %w", err)
	}

	return ExecSubprocessInDir(env, dir, f.Name(), nil, false)
}

// ExecScriptFile runs an external shell script file.
func ExecScriptFileInDir(env *config.Environment, dir, path string) error {
	if !filepath.IsAbs(path) && dir != "" {
		path = filepath.Join(dir, path)
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("script_file %q: %w", path, err)
	}
	return ExecSubprocessInDir(env, dir, path, nil, false)
}

// Debug enables debug logging for exec operations.
var Debug bool
