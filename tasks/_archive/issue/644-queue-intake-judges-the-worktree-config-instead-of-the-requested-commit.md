---
id: ISSUE-644
title: "Queue intake judges the worktree config instead of the requested commit"
type: bug
priority: P2
origin-key: "dva:ci:intake-head-config"
status: done
ownership: local
severity: medium
discovered-in: "gz-git full request for a develop commit from another checkout, 2026-12-22"
discovered-at: 2026-12-23
created: 2026-12-23
resolution: fixed
resolved-at: 2026-12-22T18:54:39Z
resolution-summary: "Resolved as fixed."
---

## Summary

`dva ci <profile> --queue --head <commit>` reads `dva.yml`, its override and its
modules from the requester's worktree, but the drain runs the config of the
requested commit. When the worktree is on another commit, intake refuses a valid
request or records one that the drain then skips.

## Reproduction

1. Commit a config whose `full` profile has an `admission` block, then commit one
   without it, and stay on the second commit.
2. Request `full` with `--queue --head <first commit>`.

`TestSubmitQueueRequestReadsTheRequestedCommitConfig` covers this and the reverse,
module, override and unreadable config cases.

## Expected vs Actual

- Expected: the request is recorded, because the requested commit admits it.
- Actual: `admission_required`, judged from the second commit.

## 소유권 — 이 저장소다

The queue intake and the config loader are both in DVA.

## Resolution

Intake loads the config through `config.ForCIFrom`, which reads each file from the
requested commit with `git cat-file`. The refusal names that commit. The worktree
is still checked for config inputs that the commit lacks or that link outside it.
