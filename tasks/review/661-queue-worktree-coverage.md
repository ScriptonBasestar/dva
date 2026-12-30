---
id: TASK-661
title: "Coalesce eligible optional ancestors across worktrees"
type: feature
priority: P0
effort: L
exec-tier: strong
status: review
depends-on: ["660-queue-effective-result.md"]
created: 2026-12-30
---

## Summary

Queue consolidation step 2 of 6. Recheck target membership at intake and before execution using the common Git directory even after worktree removal. Address ISSUE-658 scope and pinned environment differences.

## Completion Criteria

- [x] Recheck target membership at intake and before execution using the common Git directory even after worktree removal. Address ISSUE-658 scope and pinned environment differences. | verify: human — inspect regression cases and CLI output
- [x] Ten compatible ancestors leave one pending and at most one running. Keep divergent heads, different bases, executors and environments separate with reasons. | verify: human — check acceptance scenarios against the queue contract

## Verification

116aea04. TestRecheckIntegratedWorktrees and TestPinnedEnvironmentAcrossCheckouts cover removed worktrees and retained inputs. The same ancestor check is applied to each predecessor. The fixture uses two commits, not ten.
