---
id: ISSUE-628
title: "host slot tests and reuse bookkeeping consume the declared step timeout under load"
type: bug
priority: P2
effort: M
exec-tier: strong
status: done
delivered-by: 6bd08c21
quality-review: pass
quality-review-evidence: "card ## Review Attempts 7 (Grok 4.7 separate session, VERDICT: PASS, no findings, independent-ai-review on 6bd08c21)"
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
- From review attempt 1 (2026-12-06): a probe's or `mise which`'s own 10s cap stopping
  post-execution verification while the parent context is live is a timeout too, so the
  classification also checks the error; `mise which` killed by its own cap reports the
  deadline, not the kill signal. The condition test reads the armed step deadline instead of
  a 1s wall-clock ceiling. The remaining host slot tests with speed budgets
  (`TestHostSlotReleasedAfterStepFailure`, the queue half of
  `TestHostBridgeExecutionTimeoutAndQueueDeadline`) use the hang guard and a deadline the test
  fires once the step is queued. Docs name the composition deadline and keep the existing 10s
  probe and 5m provider wait caps.
- From review attempt 2 (2026-12-06): the reuse bookkeeping test reads the armed deadline
  with a long step timeout instead of needing `true` to finish within 2s; the queue-deadline
  test's profile timeout is 2m so only the fired caller deadline stops the queued step; the
  condition error table gives each case its own expected status and a short
  `condition.timeout` only to the timeout case; the reuse doc names the `mise which` cap.
- From review attempt 3 (2026-12-06): `mise which` error classification moves to
  `miseWhichError`, tested without the exec race, because os/exec's `Wait` prefers the kill's
  `*ExitError` over the context error; a parent-deadline `runMiseWhich` test is added; the
  probe and `mise which` cap is the named constant `reuseCommandTimeout`, and the profile
  deadline probe test asserts it ended before that cap; the queue half of the bridge deadline
  test uses a long step timeout and a hang-guard acquire.
- From review attempt 4 (2026-12-06): `TestHostSlotStepWaitsForRealHolderProcess` keeps
  the holder until the step logs that it is queued instead of for 500ms;
  `TestReuseVerificationNotChargedToStepTimeout` fails if post-execution verification is
  charged to the step timeout.
- From review attempt 5 (2026-12-06), as one sweep of the host slot test files rather than
  per finding: their profiles come from `slotProfile` (2m) instead of `profile`'s 5s; their
  acquire contexts, completion waits and holder pipe read use the 30s hang guard; the reuse
  probe deadline test fires a caller deadline once the probe runs and measures from there
  (`TestReuseProbeBoundedByRunDeadline`); the interrupted-verification watcher waits until the
  probe starts however late; the verification-scope test's step timeout is
  `reuseCommandTimeout-2s`, the most the probe's own cap allows; the dva-ci reference names
  every bound on the provider wait. `profile`'s 5s default stays for the other test files,
  whose deadline and composition tests depend on it.
- From review attempt 6 (2026-12-06): the verification-scope test splits the probe cap
  between the step command (`reuseCommandTimeout/2-1s`) and shell startup before the
  `reuseCommandTimeout/2` verification sleep; the heavy-exclusion bridge test asserts the
  marker is absent only after admission shows the step waiting, instead of after 200ms.

## 소유권 — 이 저장소다 (2026-12-05 명시)

실패하는 것은 dva 자체의 host slot 시험과, dva가 선언된 단계 timeout을 자기 준비 작업에
쓰는 방식이다. 고칠 곳은 이 저장소의 `internal/cirun`과 문서이고 상류 도구에 넘길 몫은 없다.

## Completion Criteria

- [x] Host slot wait tests assert the step command deadline through a probe instead of a short wall-clock budget | verify: `/usr/bin/grep -q withStepDeadlineProbe internal/cirun/host_slot_test.go && /usr/bin/grep -q withStepDeadlineProbe internal/cirun/host_slot_bridge_test.go` (observed 2026-12-06)
- [x] runReusableStep no longer arms the step timeout around reuse bookkeeping | verify: `! /usr/bin/grep -q context.WithTimeout internal/cirun/ci_reuse_step.go` (observed 2026-12-06)
- [x] runConditionedStep no longer arms the step timeout around the condition and reuse bookkeeping | verify: `! /usr/bin/grep -q context.WithDeadline internal/cirun/ci_condition.go` (observed 2026-12-06)
- [x] Docs and CHANGELOG state that the step timeout bounds only the step command | verify: `/usr/bin/grep -q "step command" CHANGELOG.md` (observed 2026-12-06)
- [x] Interrupted post-execution reuse verification is not reported as an integrity failure | verify: `/usr/bin/grep -q TestReuseVerificationInterruptedIsNotIntegrityFailure internal/cirun/ci_reuse_test.go` (observed 2026-12-06)
- [x] Config validation no longer compares condition.timeout with the step timeout | verify: `! /usr/bin/grep -q "condition.timeout must not exceed step timeout" internal/config/ci.go` (observed 2026-12-06)
- [x] Verification stopped by a probe's own cap is classified as a timeout | verify: `/usr/bin/grep -q TestReuseVerifyFailureClassification internal/cirun/ci_reuse_test.go` (observed 2026-12-06)
- [x] The condition test reads the armed step deadline | verify: `/usr/bin/grep -q TestConditionTimeNotChargedToStepTimeout internal/cirun/ci_condition_test.go` (observed 2026-12-06)
- [x] A `mise which` killed by its deadline reports the deadline, not the kill | verify: `/usr/bin/grep -q TestMiseWhichErrorReportsDeadline internal/cirun/ci_reuse_test.go` (observed 2026-12-06)
- [x] Post-execution verification is not charged to the step timeout | verify: `/usr/bin/grep -q TestReuseVerificationNotChargedToStepTimeout internal/cirun/step_timeout_scope_test.go` (observed 2026-12-06)
- [x] cirun tests pass repeatedly under concurrent load and fail when the timer is armed before the slot wait | verify: human — 부하 중 반복 실행 결과와 변이 확인을 독립 리뷰가 확인 (observed 2026-12-06: 운영자 `tmp/issue628/verify.sh` on 6bd08c21, Review Attempts 7)

## Review Attempts

### 1. 2026-12-06 — reviewer: Grok 4.7 별도 세션(`grok:01a246e3-4412-7cd1-b7ef-2defbbd9c7a4`), executor: 실행 `host-slot-budget`(3e385208)

- head `3e385208`(base `7e7c651a`)에 대해 VERDICT: FAIL. major 2건: probe·`mise which` 자체 10초
  상한으로 끝난 실행 후 검증이 무결성 실패로 분류됨, 조건 시험이 1초 벽시계 상한을 써 회귀를
  잡지 못함. minor 3건: 옛 계약을 말하는 시험 이름·주석, 기존 상한과 composition 기한을 빠뜨린
  문서, 속도 예산이 남은 host slot 시험 2개. 모두 위 Plan의 «review attempt 1» 항목대로 반영했다.
- 같은 head에서 운영자 실행(2026-12-06 00:50–01:02, load 17): `dva ci core` 통과, 범위 시험 5회
  반복 통과, slot·reuse·verify 변이 모두 의도한 시험이 실패했다.

### 2. 2026-12-06 — reviewer: Grok 4.7 별도 세션(`grok:01a246fb-e117-7983-b1fe-ba56cfcbc329`), executor: 실행 `host-slot-budget`(6d913a6e)

- head `6d913a6e`에 대해 VERDICT: PASS. 1차 다섯 지적이 모두 해소됐다고 확인했다. 남은 minor 2건
  (큐 기한 시험의 5초 프로필 예산, 재사용 부기 시험의 2초 단계 timeout)과 nit 2건(재사용 문서의
  `mise which` 상한 누락, 조건 timeout 분류를 요구하지 않는 시험)은 위 Plan의 «review attempt 2»
  항목대로 반영했다. 그래서 head가 바뀌었고 새 head는 다시 독립 리뷰를 받는다.

### 3. 2026-12-06 — reviewer: Grok 4.7 별도 세션(`grok:01a2470f-ddad-7b33-9fcf-4671ba9f1cce`), executor: 실행 `host-slot-budget`(3cd1c57e)

- head `3cd1c57e`에 대해 VERDICT: PASS. 2차 잔여 4건이 해소됐다고 확인했다. 남은 minor 2건(probe 상한과
  프로필 기한을 구분하지 못하는 시험, os/exec `Wait`의 `ExitError` 우선으로 경쟁을 타는 `mise which`
  분류)과 nit 2건(큐 절반의 짧은 단계 timeout, 합성 kill 에러를 설명하는 주석)은 위 Plan의
  «review attempt 3» 항목대로 반영했다. 같은 head의 운영자 실행(01:40–01:50, load 13.7): core 통과,
  5회 반복 통과, mutation slot·reuse·verify-parent·verify-cap·condition 모두 대상 시험 실패로 KILLED.

### 4. 2026-12-06 — reviewer: Grok 4.7 별도 세션(`grok:01a24729-695d-7563-b980-925e81ed9f07`), executor: 실행 `host-slot-budget`(16aa5bc0)

- head `16aa5bc0`에 대해 VERDICT: PASS. 3차 잔여 4건이 해소됐다고 확인했다. 남은 minor 1건(홀더를
  500ms만 잡는 실제 홀더 시험)과 nit 1건(실행 후 검증을 단계 timeout에 넣는 회귀를 잡는 시험이
  없음)은 위 Plan의 «review attempt 4» 항목대로 반영했다.

### 5. 2026-12-06 — reviewer: Grok 4.7 별도 세션(`grok:01a24741-c4ec-7c52-b310-ebd30ea9cbc1`), executor: 실행 `host-slot-budget`(b1fdf9a2)

- head `b1fdf9a2`에 대해 VERDICT: PASS. 4차 잔여 2건이 해소됐다고 확인했다. 남은 minor 3건(5초 프로필
  안의 홀더 시험, `Run` 시작부터 재는 probe 상한 구분, 30초에서 멈추는 취소 감시)과 nit 3건(10초 pipe
  read, 5초 단계 timeout, provider 대기 문서)은 같은 종류라 위 Plan의 «review attempt 5» 항목대로 범위
  안의 시험 파일 전체를 한 번에 정리했다.

### 6. 2026-12-06 — reviewer: Grok 4.7 별도 세션(`grok:01a2475e-48c9-7fe2-b46a-f485c3f2a760`), executor: 실행 `host-slot-budget`(2dcf1553)

- head `2dcf1553`에 대해 VERDICT: PASS. 1–5차 지적이 모두 해소됐고 제품 계약이 코드와 맞다고 확인했다.
  남은 minor 1건(검증 범위 시험의 sh 기동 여유 1초)과 nit 1건(이전부터 있던 200ms 배타 확인)은 위
  Plan의 «review attempt 6» 항목대로 반영했다.

### 7. 2026-12-06 — reviewer: Grok 4.7 별도 세션(`grok:01a2477b-13b0-7272-a410-f2f4e543b01c`), executor: 실행 `host-slot-budget`(6bd08c21)

- head `6bd08c21`에 대해 VERDICT: PASS, 지적 없음. 1–6차 지적이 모두 해소됐고, 단계 timeout은 슬롯 획득
  뒤에만 걸리며, 슬롯 해제·상태 분류·시험·문서가 계약과 맞다고 확인했다. `ce task review-evidence`
  PASS(evidence `e22fb000601f65bab5ccf172719d6521ab5aac7045ba25be6c18c13e7cf3e2ce`).
- 운영자 실행 `tmp/issue628/verify.sh`(사용자 터미널):
  - `16aa5bc0`, 2026-12-06 02:04–02:15, load 28.0: `dva ci core` PASS, 범위 시험 ×5 PASS, 변이 6건 KILLED.
  - `6bd08c21`, 2026-12-06 10:08–10:19, load 11.2: `dva ci core` PASS, 범위 시험 ×5 PASS, 변이 7건
    (slot·reuse·verify-parent·verify-cap·condition·mise·verify-scope) 모두 KILLED, 작업 트리 깨끗.
- 범위 밖으로 남긴 것: `profile()`의 5초 기본값은 host slot·재사용 범위 밖 시험 파일에서 그대로다. 그
  파일들의 deadline·composition 시험이 그 값에 기대며, 이 변경으로 나빠진 곳은 없다고 리뷰가 확인했다.
