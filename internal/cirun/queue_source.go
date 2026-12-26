package cirun

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// Where a submission learned its source branch, the branch its work started
// from and returns to.
const (
	sourceFromGitConfig = "git_config"
	sourceFromCETask    = "ce_task"
	sourceFromTarget    = "queue_target"
)

// queueCERun contains only the `ce task run-status` fields that bind a source
// branch to one worktree.
type queueCERun struct {
	SchemaVersion int    `json:"schemaVersion"`
	Task          string `json:"task"`
	Execution     struct {
		Source   string `json:"source"`
		Branch   string `json:"branch"`
		Worktree string `json:"worktree"`
	} `json:"execution"`
}

// resolveSourceBranch records an advisory source branch. It leaves the field
// empty rather than guess, and replacement never reads it.
func resolveSourceBranch(ctx context.Context, rec QueueRequestRecord, s *QueueSubmission) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if branch, ok := strings.CutPrefix(s.Branch, queueBranchPrefix); ok {
		// Plain Git worktrees declare it once: git config branch.<name>.ce-source <source>
		if out, err := requestGitOutput(ctx, rec.Top, "config", "--get", "branch."+branch+".ce-source"); err == nil {
			if source := strings.TrimSpace(out); config.PlainBranchName(source) {
				s.SourceBranch, s.SourceBranchFrom = source, sourceFromGitConfig
				return
			}
		}
		if task, source := ceTaskSource(ctx, rec.Top, branch, s.Kind); source != "" {
			s.SourceBranch, s.SourceBranchFrom = source, sourceFromCETask
			if s.TaskID == "" {
				s.TaskID = task
			}
			return
		}
	}
	if rec.targetGroup() {
		s.SourceBranch, s.SourceBranchFrom = strings.TrimPrefix(rec.SupersedeBranch, queueTargetRemote), sourceFromTarget
	}
}

// ceTaskSource asks CE for the execution of a linked worktree on
// dev/<actor>/<host>/<type>/<slug>. The answer counts only when it names this
// branch and this worktree.
func ceTaskSource(ctx context.Context, top, branch, kind string) (task, source string) {
	parts := strings.Split(branch, "/")
	if kind == "ci" || len(parts) != 5 || parts[0] != "dev" || submissionLabel(parts[4]) == "" || !linkedWorktree(top) {
		return "", ""
	}
	ce, err := cePath()
	if err != nil {
		return "", ""
	}
	cmd := exec.CommandContext(ctx, ce, "task", "run-status", parts[4], "--json")
	cmd.Dir = top
	cmd.WaitDelay = time.Second
	data, err := boundedOutput(cmd, 1<<20)
	if err != nil {
		return "", ""
	}
	var run queueCERun
	if json.Unmarshal(data, &run) != nil || run.SchemaVersion != 1 || run.Task != parts[4] ||
		run.Execution.Branch != branch || run.Execution.Worktree != top || !config.PlainBranchName(run.Execution.Source) {
		return "", ""
	}
	return run.Task, run.Execution.Source
}
