package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
	"github.com/ScriptonBasestar/dva/internal/deadline"
)

// haltExitTimeout bounds the wait for a SIGTERM'd process in Stop and Down unless the entry
// declares stop_timeout. Ten seconds is Docker's default stop grace period.
// Both retain the PID file until exit is confirmed so Up cannot launch a
// replacement while the original process is still shutting down.
const (
	haltExitTimeout      = 10 * time.Second
	haltExitPollInterval = 50 * time.Millisecond
)

// stopTimeout is how long Stop and Down wait for this entry to exit after SIGTERM.
func stopTimeout(cfg *config.ProcessPluginConfig) time.Duration {
	if cfg == nil || cfg.StopTimeout <= 0 {
		return haltExitTimeout
	}
	return time.Duration(cfg.StopTimeout) * time.Second
}

// waitForProcessExit polls until pid is no longer running, ctx is cancelled, or timeout
// elapses. It returns false (not true) on cancellation or timeout so the caller can decide
// whether to warn rather than assume the process is gone.
func waitForProcessExit(ctx context.Context, pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if !IsProcessRunning(pid) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(haltExitPollInterval):
		}
	}
}

// EntryDir resolves an entry's declared directory against the config directory.
//
// Empty means the config directory itself, and a relative path is relative to it — not to the
// shell's cwd, which is what a bare exec.Cmd would use and what the caller's terminal happens
// to be sitting in.
//
// Exported because `dva build` resolves runners.native.build's directory and this plugin
// resolves runners.native.run's, and they describe the same entry. Two copies of the rule
// would let `build` compile in one tree while `up` runs from another, which produces no error
// at all — just a stale binary and a build whose output nothing reads.
func EntryDir(configDir, dir string) string {
	// Whitespace is trimmed before the empty test so that a dir: of blanks resolves to the
	// config directory rather than to a subdirectory named with spaces. This was the only
	// behavioural difference between this function and the resolver's own copy of the same
	// rule, which TASK-374 folded in here; the stricter reading wins because a blank dir is
	// a typo in every case and a real directory in none.
	dir = strings.TrimSpace(dir)
	switch {
	case dir == "":
		return configDir
	case filepath.IsAbs(dir):
		return dir
	default:
		return filepath.Join(configDir, dir)
	}
}

// ProcessPlugin manages local processes as services.
type ProcessPlugin struct{}

func (p *ProcessPlugin) Name() string { return "process" }

func (p *ProcessPlugin) Up(ctx context.Context, pctx *PluginContext) (*Result, error) {
	cfg := pctx.Entry.Process
	if cfg == nil {
		return &Result{}, nil
	}

	if pctx.DryRun {
		pctx.Logger.Info("dry-run", "command", cfg.Command, "dir", cfg.Dir)
		return &Result{}, nil
	}

	name := pctx.Entry.Name
	dir := EntryDir(pctx.ConfigDir, cfg.Dir)

	// Check if already running
	pidFile := pctx.PidFile(name)
	if data, err := os.ReadFile(pidFile); err == nil {
		pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
		if pid > 0 && IsProcessRunning(pid) {
			pctx.Logger.Info("already running", "name", name, "pid", pid)
			return &Result{
				Services: []ServiceStatus{{
					Name:  name,
					State: "running",
				}},
			}, nil
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if held := heldHealthEndpoints(ctx, pctx.Entry.HealthChecks, pctx.Env); len(held) > 0 {
		return nil, fmt.Errorf("process up %s: %s already accepts connections before start — another process owns the port this entry's health check probes; stop it or give this entry a different port (e.g. ${WEB_PORT:-...})",
			name, strings.Join(held, ", "))
	}
	if err := startLocalProcess(name, cfg.Command, dir, pctx); err != nil {
		return nil, fmt.Errorf("process up %s: %w", name, err)
	}

	fmt.Fprintf(os.Stderr, "[+] started %s\n", name)

	return &Result{
		Services: []ServiceStatus{{
			Name:  name,
			State: "running",
		}},
	}, nil
}

func (p *ProcessPlugin) Down(ctx context.Context, pctx *PluginContext) error {
	if pctx.DryRun {
		pctx.Logger.Info("dry-run", "action", "remove process", "name", pctx.Entry.Name)
		return nil
	}
	return p.removeProcess(ctx, pctx)
}

func (p *ProcessPlugin) Stop(ctx context.Context, pctx *PluginContext) error {
	if pctx.DryRun {
		pctx.Logger.Info("dry-run", "action", "stop process", "name", pctx.Entry.Name)
		return nil
	}
	return p.haltProcess(ctx, pctx)
}

func (p *ProcessPlugin) Status(ctx context.Context, pctx *PluginContext) ([]ServiceStatus, error) {
	name := pctx.Entry.Name
	pidFile := pctx.PidFile(name)

	data, err := os.ReadFile(pidFile)
	if err != nil {
		return []ServiceStatus{{Name: name, State: "stopped"}}, nil
	}

	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	statuses, err := managedProcessStatus(name, pidFile, pid)
	if err == nil && len(statuses) == 1 {
		switch statuses[0].State {
		case "running":
			statuses[0].Drift = checkoutDrift(pctx, name)
			// Running, but is the health port its own (TASK-631)?
			report := checkHealthPortOwners(pctx.Entry.HealthChecks, pctx.Env, pid)
			if len(report.Mismatched) > 0 {
				statuses[0].State = "error"
			}
			statuses[0].Extra = report.extra()
		case "stopped":
			// The pid file says dva started it; if its health port still answers, the server
			// escaped tracking rather than stopped (TASK-629) — unless `dva stop` ended that
			// process itself, so whatever answers now is not it (TASK-632).
			if wasHalted(pctx, name) {
				break
			}
			if held := heldHealthEndpoints(ctx, pctx.Entry.HealthChecks, pctx.Env); len(held) > 0 {
				statuses[0].State = "error"
				statuses[0].Extra = map[string]string{escapedExtraKey: strings.Join(held, ", ")}
			}
		}
	}
	return statuses, err
}

// haltProcess sends SIGTERM but preserves the PID file so the process
// can be restarted quickly via `dva stack up` (Vagrant halt semantics).
//
// It waits (bounded by stopTimeout) for the process to actually exit before returning,
// so a caller that immediately re-checks or re-starts this same entry — e.g. Orchestrator's
// Restart, which is Stop followed by Up — never observes the still-shutting-down process
// through Up's "already running" PID-file check and mistakenly skips starting a replacement.
func (p *ProcessPlugin) haltProcess(ctx context.Context, pctx *PluginContext) error {
	name := pctx.Entry.Name
	pidFile := pctx.PidFile(name)
	timeout := stopTimeout(pctx.Entry.Process)

	data, err := os.ReadFile(pidFile)
	if err != nil {
		return nil // not running
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return nil
	}

	if !signalableProcessGroupPID(pid) {
		removeEntryState(pctx, name)
		return nil
	}
	if err := requireProcessGroupPID(pid, pidFile); err != nil {
		return fmt.Errorf("stop %s: %w", name, err)
	}
	if pid > 0 && IsProcessRunning(pid) {
		if err := terminateProcessGroup(pid); err == nil {
			fmt.Fprintf(os.Stderr, "[-] stopped %s (pid %d)\n", name, pid)
			if !waitForProcessExit(ctx, pid, timeout) {
				fmt.Fprintf(os.Stderr, "[warn] %s (pid %d) did not exit within %s of stop\n", name, pid, timeout)
				// The process ignored SIGTERM past its stop timeout and is still running.
				// Report this as a real failure — not nil/success — so a caller that only
				// checks the exit code (CI, scripts, or Restart's Stop-then-Up sequencing)
				// doesn't believe stop/restart worked when the original process is still
				// alive and no replacement was started.
				return fmt.Errorf("stop %s: pid %d did not exit within %s", name, pid, timeout)
			}
			// Only a stop that ended the process itself is marked: a pid already dead
			// here may have left an escaped server behind, which status keeps reporting.
			markHalted(pctx, name)
		} else if errors.Is(err, errProcessGroupsUnsupported) {
			return fmt.Errorf("stop %s: %w", name, err)
		}
	}
	// PID file preserved — process can be restarted by up
	return nil
}

// removeProcess sends SIGTERM and, once the process has exited, removes PID/log files
// (Vagrant destroy semantics). Keeping those files on a failed stop prevents a live,
// untracked process from being started a second time.
func (p *ProcessPlugin) removeProcess(ctx context.Context, pctx *PluginContext) error {
	name := pctx.Entry.Name
	pidFile := pctx.PidFile(name)
	timeout := stopTimeout(pctx.Entry.Process)
	logFile := pctx.LogFile(name)

	data, err := os.ReadFile(pidFile)
	if err != nil {
		return nil // not running
	}

	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		removeEntryState(pctx, name)
		return nil
	}

	if signalableProcessGroupPID(pid) {
		if err := requireProcessGroupPID(pid, pidFile); err != nil {
			return fmt.Errorf("remove %s: %w", name, err)
		}
		if IsProcessRunning(pid) {
			if err := terminateProcessGroup(pid); err != nil {
				return fmt.Errorf("remove %s: terminate pid %d: %w", name, pid, err)
			}
			if !waitForProcessExit(ctx, pid, timeout) {
				if err := ctx.Err(); err != nil {
					return fmt.Errorf("remove %s: pid %d did not exit: %w", name, pid, err)
				}
				return fmt.Errorf("remove %s: pid %d did not exit within %s", name, pid, timeout)
			}
		}
	}

	removeEntryState(pctx, name)
	_ = os.Remove(logFile)
	fmt.Fprintf(os.Stderr, "[-] removed %s (pid %d)\n", name, pid)
	return nil
}

// startLocalProcess starts a command in background, saves PID and redirects output to log.
//
// An invalid or expired DVA_DEADLINE is refused before anything starts. A started service is
// not bounded by it: a detached service outlives the dva that started it by design.
func startLocalProcess(name, command, dir string, pctx *PluginContext) error {
	if _, err := deadline.Start(time.Now()); err != nil {
		return fmt.Errorf("local background process %q: %w", name, err)
	}
	cmd := exec.Command("sh", "-c", command)
	if err := configureProcessGroup(cmd); err != nil {
		return fmt.Errorf("local background process %q: %w", name, err)
	}

	pidDir := pctx.StateDir(config.PidsDirName)
	logDir := pctx.StateDir(config.LogsDirName)

	if err := os.MkdirAll(pidDir, 0755); err != nil {
		return fmt.Errorf("create pid dir: %w", err)
	}
	if err := os.MkdirAll(logDir, 0755); err != nil {
		return fmt.Errorf("create log dir: %w", err)
	}

	logFile, err := os.Create(filepath.Join(logDir, name+".log"))
	if err != nil {
		return fmt.Errorf("create log file: %w", err)
	}

	cmd.Dir = dir
	cmd.Stdout = logFile
	cmd.Stderr = logFile

	// Pass accumulated environment variables to the process
	cmd.Env = pctx.Env.EnvSlice()

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return fmt.Errorf("start: %w", err)
	}

	pidPath := filepath.Join(pidDir, name+".pid")
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(cmd.Process.Pid)), 0644); err != nil {
		if signalableProcessGroupPID(cmd.Process.Pid) {
			_ = terminateProcessGroup(cmd.Process.Pid)
		}
		_ = logFile.Close()
		_ = os.Remove(filepath.Join(logDir, name+".log"))
		return fmt.Errorf("save pid: %w", err)
	}
	if err := writeIdentity(pctx, name, cmd.Process.Pid); err != nil {
		if signalableProcessGroupPID(cmd.Process.Pid) {
			_ = terminateProcessGroup(cmd.Process.Pid)
		}
		_ = logFile.Close()
		_ = os.Remove(pidPath)
		_ = os.Remove(filepath.Join(logDir, name+".log"))
		return fmt.Errorf("save identity: %w", err)
	}
	// A new process is tracked now, so an earlier deliberate stop no longer explains a
	// dead pid with an answering port (TASK-632).
	clearHalted(pctx, name)

	_ = logFile.Close()

	// Reap zombie in background goroutine
	go func() { _ = cmd.Wait() }()

	return nil
}

// IsProcessRunning checks if a process with the given PID is still alive.
func IsProcessRunning(pid int) bool {
	return isProcessRunning(pid)
}
