package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ScriptonBasestar/dva/internal/config"
	dvaexec "github.com/ScriptonBasestar/dva/internal/exec"
)

// LocalRunner executes commands directly on the host.
type LocalRunner struct {
	Cmd  *ResolvedCommand
	Opts RunOptions
}

// Execute runs the command locally via exec.
func (r *LocalRunner) Execute(env *config.Environment) error {
	return r.runForm(env, classifyForm(r.Cmd))
}

// runForm runs one execution form. Split from Execute so a test can hand it a form no case
// covers and see what happens; the answer used to be "the last if runs" and is now an error.
//
// The precedence this switch used to spell out — steps > script_file > script > list > command
// — moved to classifyForm, which is the only copy of it now. This runner is the one that had
// it right, so nothing here changes what runs; what changes is that the other two runners read
// their form from the same place rather than from a paraphrase.
func (r *LocalRunner) runForm(env *config.Environment, form execForm) error {
	cmd := r.Cmd

	// script_file is resolved before selecting the child directory so a relative path with no config in
	// hand keeps meaning "relative to where dva was invoked", as it did before TASK-313.
	scriptPath := cmd.ScriptFile
	if form == formScriptFile && !filepath.IsAbs(scriptPath) {
		if r.Opts.Config != nil {
			scriptPath = filepath.Join(r.Opts.Config.FileDir(), scriptPath)
		} else if abs, err := filepath.Abs(scriptPath); err == nil {
			scriptPath = abs
		}
	}

	dir, err := r.resolveWorkdir(env)
	if err != nil {
		return err
	}

	switch form {
	case formSteps:
		return r.executeSteps(env, dir, cmd.Steps)

	case formScriptFile:
		return dvaexec.ExecScriptFileInDir(env, dir, scriptPath)

	case formScript:
		return dvaexec.ExecScriptInlineInDir(env, dir, cmd.Script)

	case formCommandList:
		// One subprocess per line, stopping at the first failure, and no arguments appended —
		// this is the behaviour the other two runners are being brought to, so it is worth
		// naming rather than leaving as whatever ExecSequential happens to do.
		return dvaexec.ExecSequentialInDir(env, dir, cmd.CommandLines, cmd.Shell)

	case formCommand:
		single := strings.TrimSpace(cmd.Command)
		args := commandArgs(cmd)
		return dvaexec.ExecReplaceInDir(env, dir, single, args, cmd.Shell)

	default:
		return unhandledFormError("local", form)
	}
}

// executeSteps runs ProvisionItems sequentially (reuses provision runner logic).
// The loop lives in runStepLoop, shared with the compose and kubectl runners; this supplies only
// the part that differs — how a step's run: commands reach the host.
func (r *LocalRunner) executeSteps(env *config.Environment, dir string, steps []config.ProvisionItem) error {
	return runStepLoop(env, r.Opts.Config, dir, steps, func(cmds []string) error {
		// Shell mode is unconditionally true here, as it has always been on this path: a step's
		// run: string is written as a shell line, not as an argv.
		return dvaexec.ExecSequentialInDir(env, dir, cmds, true)
	})
}

// resolveWorkdir anchors explicit relative paths at the configuration directory.
func (r *LocalRunner) resolveWorkdir(env *config.Environment) (string, error) {
	dir := strings.TrimSpace(r.Cmd.Workdir)
	if dir == "" {
		if env != nil {
			dir = strings.TrimSpace(env.WorkDir())
		}
		if dir == "" {
			return "", nil
		}
	}
	resolved := dir
	if !filepath.IsAbs(resolved) && strings.TrimSpace(r.Cmd.Workdir) != "" && r.Opts.Config != nil {
		resolved = filepath.Join(r.Opts.Config.FileDir(), resolved)
	}
	resolved, err := filepath.Abs(resolved)
	if err != nil {
		return "", fmt.Errorf("workdir %q: %w", dir, err)
	}
	info, err := os.Stat(resolved)
	switch {
	case os.IsNotExist(err):
		return "", fmt.Errorf("workdir %q: directory not found (resolved to %s)", dir, resolved)
	case err != nil:
		return "", fmt.Errorf("workdir %q: %w", dir, err)
	case !info.IsDir():
		return "", fmt.Errorf("workdir %q: not a directory (resolved to %s)", dir, resolved)
	}
	return resolved, nil
}
