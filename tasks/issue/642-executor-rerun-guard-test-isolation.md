---
id: ISSUE-642
title: "Executor re-run guard tests stop at missing authorization"
type: bug
priority: P3
origin-key: "dva/executor-rerun-guard-test-isolation"
status: todo
ownership: local
severity: low
discovered-in: "TASK-656 done review of develop 086adffb"
discovered-at: 2026-12-23
created: 2026-12-23
---

## Summary

The executor re-run guard in `internal/cirun/executor_store.go` accepts `rerun_of` only for the latest
failed request with a verified receipt. The guard is present, but its negative tests no longer isolate it.
Since `2dae3483`, `executorRequest("start", ...)` sends an unissued plan, so authorization returns the same
`conflict` code. Removing the guard would leave those tests green. Found by reading; no mutation was run.

## Reproduction

1. Read the `three` start in `TestExecutorQueueLifecycle` and the `retry` start in
   `TestExecutorUncertainResultNeverResubmits` in `internal/cirun/executor_test.go`.
2. Remove the `a.retry != ""` block from `executorAttempt.submit` in a disposable review copy.
3. Run both tests through the remote test route. They are expected to pass without the guard.

## Expected vs Actual

- Expected: The negative re-run cases fail when the re-run guard is removed.
- Actual: Both cases expect `conflict`, which the missing authorization also returns.
