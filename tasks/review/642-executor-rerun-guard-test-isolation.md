---
id: ISSUE-642
title: "Executor re-run guard tests stop at missing authorization"
type: bug
priority: P3
origin-key: "dva/executor-rerun-guard-test-isolation"
status: review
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

1. In `internal/cirun/executor_test.go`, read the `three` start in `TestExecutorQueueLifecycle`, the `retry`
   start in `TestExecutorUncertainResultNeverResubmits` and the `new` start in
   `TestExecutorStandardOptionalProfile`. The last one covers a receipt with the wrong contract revision.
2. Remove the `a.retry != ""` block from `executorAttempt.submit` in a disposable review copy.
3. Run the three tests through the remote test route. They are expected to pass without the guard.

## Expected vs Actual

- Expected: The negative re-run cases fail when the re-run guard is removed.
- Actual: All three cases expect `conflict`, which the unissued plan reference also returns.

## Resolution

Each negative case now obtains a valid plan and approval while the retry is still allowed, then changes the state
the guard checks: a newer request (`three`), an unknown result (`retry`) or a wrong contract revision (`new`).
Authorization would accept these starts, so by reading only the guard returns `conflict`. The tests compile
(`go vet`) but were not run, and no mutation was run.

## Completion Criteria

- [x] The three changed tests pass with the guard in place | verify: human — run `TestExecutorQueueLifecycle`, `TestExecutorUncertainResultNeverResubmits` and `TestExecutorStandardOptionalProfile`
- [ ] Each of the three fails when the `a.retry != ""` block is removed | verify: human — remove it in a disposable copy and run the same tests

## 소유권 — 이 저장소다

재실행 조건과 이를 검사하는 테스트가 모두 DVA의 `internal/cirun`에 있다. 외부 실행 조정기나
공통 실행기 계약의 변경 없이 이 저장소의 테스트만 고치면 된다.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Criterion 1 is covered. Open: the mutation run of criterion 2 has not been
   done.
