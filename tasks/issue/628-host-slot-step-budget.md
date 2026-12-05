---
id: ISSUE-628
title: "host slot tests and reuse bookkeeping consume the declared step timeout under load"
type: bug
priority: P2
effort: M
exec-tier: strong
status: todo
severity: medium
ownership: local
discovered-in: "host slot tests and reuse bookkeeping consume the declared step timeout under load"
discovered-at: 2026-12-05
created: 2026-12-05
---

## Summary

During the TASK-636 closing run (2026-12-05, develop 6a1d335c, host load 10–27), `dva ci core`
failed cirun on three host slot tests with `context deadline exceeded`. The tests are
independent, not cascading, and the first one also fails 2/5 at 5edfcff6, before TASK-636.

Two causes:

1. Test design. `TestHostBridgeQueueWaitSeparateFromExecutionTimeout` (100ms step timeout)
   and `TestHostSlotWaitExcludedFromStepTimeout` (1s timeout, `sleep 0.5`) use a short real
   time budget as the detector for "the slot wait is not charged to the step timeout". Under
   load the command itself exceeds the budget. Their wait lower bounds (`>= 150ms` after a
   500ms hold, `>= 1.5s` after a 2s hold) also fail when the `Run` goroutine reaches the slot
   late.
2. Product contract. `runReusableStep` arms the declared step timeout around dva's own reuse
   bookkeeping (reuse key planning, reuse lookup, post-execution input verification, which
   runs `git` lookups), not only around the step command. A user who declares `timeout: 1s`
   can see the step time out in dva's bookkeeping. The serialized reuse test
   (`host_slot_test.go`, `locate git common directory: context deadline exceeded`) shows it.
   Which `reuseFor` call hit the deadline was not recorded.

ISSUE-627 fixed the same test class for two "does not claim" tests by replacing a speed
budget with a hang guard.

## Reproduction

1. Run `dva ci core` (cirun) on a host with load average above 10.
2. `TestHostBridgeQueueWaitSeparateFromExecutionTimeout` fails 2/5 alone at 5edfcff6.

## Expected vs Actual

- Expected: the tests check that the step timeout is armed after the slot is acquired,
  independent of host load; the declared step timeout bounds only the step command.
- Actual: the tests depend on wall-clock margins; dva bookkeeping consumes the declared step
  timeout.

## Plan

- Tests: long hang guards; a context-key probe records the step command's deadline; assert
  `deadline >= released + timeout`; start the hold only after the waiter is queued.
- Product: each declared timeout bounds only its own command: `condition.timeout` the
  condition command, the step timeout the step command (armed in `runStep` after the slot is
  granted). DVA's own work (the slot wait, reuse key planning, lookup, post-execution
  verification and saving) runs under the parent context: profile timeout, end-to-end
  deadline, caller deadline, cancellation. No dedicated cap is added for that work. Remove
  `hostSlotOriginKey` and the re-arm block that compensated for the slot wait.
- Document the contract in the reuse docs, the CI configuration reference and CHANGELOG.
- Found while running the change (2026-12-05): post-execution reuse verification stopped by
  the profile deadline or cancellation was reported as a reuse integrity `failed`; classify it
  from the context as the other preparation failures are. Config validation required
  `condition.timeout <= step timeout`, which only made sense when the condition spent the
  step's budget; drop that comparison and keep the profile cap. Tests with a trivial condition
  used a 1s condition timeout as a speed budget; use the 5s profile limit.

## 소유권 — 이 저장소다 (2026-12-05 명시)

실패하는 것은 dva 자체의 host slot 시험과, dva가 선언된 단계 timeout을 자기 준비 작업에
쓰는 방식이다. 고칠 곳은 이 저장소의 `internal/cirun`과 문서이고 상류 도구에 넘길 몫은 없다.

## Completion Criteria

- [ ] Host slot wait tests assert the step command deadline through a probe instead of a short wall-clock budget | verify: `/usr/bin/grep -q withStepDeadlineProbe internal/cirun/host_slot_test.go && /usr/bin/grep -q withStepDeadlineProbe internal/cirun/host_slot_bridge_test.go`
- [ ] runReusableStep no longer arms the step timeout around reuse bookkeeping | verify: `! /usr/bin/grep -q context.WithTimeout internal/cirun/ci_reuse_step.go`
- [ ] runConditionedStep no longer arms the step timeout around the condition and reuse bookkeeping | verify: `! /usr/bin/grep -q context.WithDeadline internal/cirun/ci_condition.go`
- [ ] Docs and CHANGELOG state that the step timeout bounds only the step command | verify: `/usr/bin/grep -q "step command" CHANGELOG.md`
- [ ] Interrupted post-execution reuse verification is not reported as an integrity failure | verify: `/usr/bin/grep -q TestReuseVerificationInterruptedIsNotIntegrityFailure internal/cirun/ci_reuse_test.go`
- [ ] Config validation no longer compares condition.timeout with the step timeout | verify: `! /usr/bin/grep -q "condition.timeout must not exceed step timeout" internal/config/ci.go`
- [ ] cirun tests pass repeatedly under concurrent load and fail when the timer is armed before the slot wait | verify: human — 부하 중 반복 실행 결과와 변이 확인을 독립 리뷰가 확인
