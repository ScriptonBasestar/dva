package cirun

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ScriptonBasestar/dva/internal/config"
)

// QueueSubmission is advisory. Never use it to grant access, build a key,
// select a worker, or determine whether a request may be cancelled.
type QueueSubmission struct {
	// The caller's validated interval, before combining landed checks.
	RequestedBase    string `json:"requested_base,omitempty"`
	RequestedHead    string `json:"requested_head,omitempty"`
	PurposeReference string `json:"purpose_reference_hash,omitempty"`
	QueueIntent
	At                time.Time `json:"at"`
	Outcome           string    `json:"outcome"`
	Kind              string    `json:"kind"`
	Runtime           string    `json:"runtime"`
	HostID            string    `json:"host_id,omitempty"`
	Orchestrator      string    `json:"orchestrator,omitempty"`
	SessionID         string    `json:"session_hash,omitempty"`
	TaskID            string    `json:"task_id,omitempty"`
	Trigger           string    `json:"trigger"`
	PurposeSource     string    `json:"purpose_source,omitempty"`
	IntakePath        string    `json:"intake_path,omitempty"`
	Branch            string    `json:"branch,omitempty"`
	SourceBranch      string    `json:"source_branch,omitempty"`
	SourceBranchFrom  string    `json:"source_branch_from,omitempty"`
	RepositoryID      string    `json:"repository_id,omitempty"`
	RepositoryLocalID string    `json:"repository_local_id,omitempty"`
	WorktreeID        string    `json:"worktree_hash,omitempty"`
	PipelineID        string    `json:"gitlab_pipeline_id,omitempty"`
	BuildID           string    `json:"pipechain_build_id,omitempty"`
	Version           string    `json:"dva_version,omitempty"`
	Revision          string    `json:"dva_revision,omitempty"`
}

const maxQueueSubmissions = 32

// Intake paths describe how the CLI submitted work. They are advisory and
// do not identify the user's reason for requesting a check.
const (
	IntakePathStaged       = "staged"
	IntakePathExplicitHead = "explicit_head"
	IntakePathCheckout     = "checkout"
	IntakePathWaitHandoff  = "wait_handoff"
)

func validIntakePath(path string) string {
	switch path {
	case IntakePathStaged, IntakePathExplicitHead, IntakePathCheckout, IntakePathWaitHandoff:
		return path
	default:
		return ""
	}
}

func (r *QueueRequestRecord) observeSubmission(sub QueueSubmission) {
	r.Submissions = append(r.Submissions, sub)
	if extra := len(r.Submissions) - maxQueueSubmissions; extra > 0 {
		// Preserve the first observation, even if it is a join on a legacy record.
		r.Submissions = append(r.Submissions[:1], r.Submissions[1+extra:]...)
		r.SubmissionsDropped += uint64(extra)
	}
}

var queueLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)
var queueBranch = regexp.MustCompile(`^refs/heads/[A-Za-z0-9._/-]{1,180}$`)

func submissionLabel(values ...string) string {
	for _, v := range values {
		if queueLabel.MatchString(v) {
			return v
		}
	}
	return ""
}

func submissionOrigin(get func(string) string) QueueSubmission {
	s := QueueSubmission{
		Kind: "unknown", Runtime: "unknown", Trigger: "unknown",
		HostID:       submissionLabel(get("GIT_WORK_HOST")),
		TaskID:       submissionLabel(get("DVA_CI_TASK_ID"), get("CE_TASK_ID")),
		RepositoryID: submissionLabel(get("DVA_CI_REPOSITORY_ID")),
		PipelineID:   submissionLabel(get("CI_PIPELINE_ID")),
		BuildID:      submissionLabel(get("PIPECHAIN_BUILD_ID")),
	}
	session := get("DVA_CI_SESSION_ID")
	actor := strings.ToLower(submissionLabel(get("DVA_CI_RUNTIME"), get("CE_TASK_ACTOR"), get("AI_AGENT"), get("GIT_WORK_ACTOR")))
	switch {
	case s.BuildID != "":
		s.Kind, s.Runtime = "ci", "pipechain"
	case get("GITLAB_CI") == "true":
		s.Kind, s.Runtime = "ci", "gitlab-runner"
	default:
		if get("DVA_CI_RUNTIME") == "" {
			switch {
			case get("CODEX_THREAD_ID") != "":
				actor = "codex"
			case get("CLAUDECODE") == "1":
				actor = "claude"
			}
		}
		switch actor {
		case "claude", "codex", "hermes", "opencode", "gemini":
			s.Kind, s.Runtime = "ai_agent", actor
		case "terminal", "ide":
			s.Kind, s.Runtime = "human", actor
		case "scheduler", "git-hook", "ce":
			s.Kind, s.Runtime = "automation", actor
		}
	}
	if s.Runtime == "codex" && session == "" {
		session = get("CODEX_THREAD_ID")
	}
	if s.Runtime == "claude" && session == "" {
		session = get("CLAUDE_SESSION_ID")
	}
	if session != "" && len(session) <= 256 {
		s.SessionID = fmt.Sprintf("%x", sha256.Sum256([]byte("dva-session:"+session)))
	}
	if get("DVA_CI_ORCHESTRATOR") == "herdr" {
		s.Orchestrator = "herdr"
	}
	switch trigger := get("DVA_CI_TRIGGER"); trigger {
	case "manual", "agent", "pre_commit", "pre_push", "integration", "post_integration", "deployment", "scheduled", "retry", "recovery":
		s.Trigger = trigger
	}
	return s
}

// A reference links an agent declaration to an external gate or user instruction.
// Its shape and purpose can be checked locally, its authority cannot.
const PurposeUnverified = "agent_queue_purpose_reference_missing"

func (s *QueueSubmission) checkPurposeReference(raw string) error {
	if s.Kind != "ai_agent" || !s.protected() || raw == "" {
		return nil
	}
	purpose, id, ok := strings.Cut(raw, ":")
	if !ok || purpose != s.QueuePurpose || !queueLabel.MatchString(id) {
		return fmt.Errorf("DVA_CI_PURPOSE_REF must match --queue-purpose and use user:<instruction-id> or required:<gate-id>")
	}
	s.PurposeReference = fmt.Sprintf("%x", sha256.Sum256([]byte("dva-purpose:"+raw)))
	return nil
}

func queueSubmission(ctx context.Context, rec QueueRequestRecord) QueueSubmission {
	s := submissionOrigin(os.Getenv)
	s.QueueIntent = rec.QueueIntent
	if plan := rec.rangePlan; plan != nil {
		s.RequestedBase, s.RequestedHead = plan.originalBase, plan.originalHead
	}
	s.Version, s.Revision = config.Version, config.ResolvedCommit().Value
	s.RepositoryLocalID = localCloneID(rec.CommonDir)
	s.WorktreeID = fmt.Sprintf("%x", sha256.Sum256([]byte(rec.Top)))
	resolveSubmissionCheckout(ctx, rec, &s)
	// Last and with its own budget: the CE lookup is slow.
	resolveSourceBranch(ctx, rec, &s)
	return s
}

func resolveSubmissionCheckout(ctx context.Context, rec QueueRequestRecord, s *QueueSubmission) {
	// Only claim a branch when the local ref actually names the requested commit.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if s.HostID == "" {
		if host, err := requestGitOutput(ctx, rec.Top, "config", "--global", "--get", "ce.workHost"); err == nil {
			s.HostID = submissionLabel(strings.TrimSpace(host))
		}
	}
	if ref := branchAt(ctx, rec.Top, rec.Head); queueBranch.MatchString(ref) {
		s.Branch = ref
	}
	resolveQueueContext(ctx, rec, s)
}
