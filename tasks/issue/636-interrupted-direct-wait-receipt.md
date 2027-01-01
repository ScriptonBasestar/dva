---
id: ISSUE-636
title: "Interrupted direct admission can leave a waiting receipt past its deadline"
type: bug
priority: P1
origin-key: "dva:direct-wait:abandoned-receipt"
status: todo
ownership: local
severity: medium
discovered-in: "split-ci-budgets: supervised dva ci dev before installation"
discovered-at: 2026-12-12
created: 2026-12-12
---

## Summary

DVA 0.5.3 managed dev on macOS waited under memory and swap pressure. The supervising command exited with context deadline exceeded. More than seven minutes after the 20:25:43 KST start on 2026-12-12, dva ci status --json still showed cb2fc4d3e4e2915b9c7855b8a712b554 as waiting with no finish time, despite the five-minute total limit. An operator cannot distinguish this receipt from an active waiter. Detect abandoned pre-admission receipts without marking live waiters stale. Observed once, termination mechanism unconfirmed.

## Reproduction

1. Observe a supervised managed direct dev request waiting for device pressure to clear.
2. After the supervisor exits at its external deadline, inspect the receipt after the profile deadline.
3. Compare with an uninterrupted waiter. Independent reproduction is pending.

## Expected vs Actual

- Expected: A terminated request is distinguishable from a live waiter.
- Actual: Both the receipt and its admission outcome still said waiting.

## 소유권 — 이 저장소다

DVA가 장비 입장 대기 기록을 쓰고 조회 시 실행 상태를 판정한다.
`01027cc1`부터 대기 잠금이 있는 기록은 잠금 보유 여부에 따라
`active`와 `stale`로 구분한다. 잠금 정보가 없는 구형 기록은 `unknown`이다.

## Comparison with the supervised exit

By reading `cirun.Run`, `liveReport` and `waitDevice`; nothing was run. The original observation used DVA 0.5.3,
before `01027cc1`. `Run` takes the waiting lock before it writes the first `waiting` receipt and keeps it through
the device and admission waits, so every way a supervisor can end the run is covered:

| Exit | Receipt afterwards |
|---|---|
| SIGINT, SIGTERM or SIGHUP | The context is cancelled and the deferred write records `canceled` before the lock is released |
| Wait or total deadline | The deferred write records `timed_out` |
| SIGKILL, or a crash | The OS releases the lock; status reports `stale`, "waiting receipt has no active lock" |
| Supervisor exits, `dva` survives | `active`, which is correct; the total limit still ends the wait |

No code gap was found. In the `stale` case `admission.outcome` keeps its last value, `waiting`, while `status` and
`admission.liveness` both say `stale`, so the two cases stay distinguishable. `TestInterruptedAdmissionOwner`
kills a real child process (SIGKILL) during the lease wait and during the device-pressure wait, and checks
`active` before and `stale` after. `TestWaitingReceiptLiveness` covers the lock release in-process.

## Completion Criteria

- [ ] A supervised managed direct run killed while it waits is reported as `stale`, and a live waiter as `active` | verify: human — end a supervisor at its deadline during a device-pressure wait and read `dva ci status --json`
