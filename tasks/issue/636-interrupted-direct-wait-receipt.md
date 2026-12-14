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
원래 관찰한 감독 프로세스 종료 경로의 재현 여부와 이 구분을 대조해야 한다.
