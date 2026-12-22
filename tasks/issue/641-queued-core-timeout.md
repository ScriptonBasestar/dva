---
id: ISSUE-641
title: "Queued core unit timeout findings"
type: bug
priority: P1
origin-key: "dva/core-timeout-observation/388bbbde"
status: todo
ownership: local
severity: medium
discovered-in: "DVA core queue result 20261216T013932Z-8d1315b4"
discovered-at: 2026-12-17
created: 2026-12-17
---

## Summary

### F1 Queued core stopped before build

A macOS queue run failed in the unit test step on 57e94cfa.
The failed package reached the five-minute Go timeout boundary. The step later exhausted
its seven-minute budget. The output does not identify a failing assertion or prove a hang.

## Reproduction

### F1 Queued core stopped before build

Observed on 2026-12-17 KST in request 20261216T013932Z-8d1315b4, attempt
6e2d8d29c77434adab3e5ab66175b510, measurement 388bbbde166b8d7ace6d41c5fff2d01a.
The core test step used two jobs with race detection and coverage.
Package id-4711c966064be1ff7d2164b2 reported FAIL after 300.955 seconds.
Collection was partial with four unfinished events. This has not been reproduced on
the current develop tip. Compare a managed run with the same limits before attributing
the delay to a specific test or changing the budgets.

Observed again on 2026-12-22 KST in the `full` request 20261220T172855Z-7f608630 on
96207fd1, receipt 6eeb36452ac356f5ea18689bed6696e6. One package failed after 300.895
seconds and the step ended after 720.962 seconds. The metrics name two unfinished
tests, both in `internal/cirun`; one is `TestDrainJUnitRetention`. No assertion failure
was reported, but collection was partial. The log hashes the failed package name, so
`internal/cirun` is inferred from the unfinished tests. The evidence does not prove
which test is slow, or whether host load is the cause.

## Expected vs Actual

### F1 Queued core stopped before build

Core should complete the unit suite and reach build within its declared budgets.
Instead test ended with timed_out after 420.147 seconds at step 9 of 10.
The queue result reports one failed step. Unfinished events alone cannot establish
which test caused the delay. Preserve the local output privacy contract during diagnosis.

## 소유권 — 이 저장소다

DVA owns the package timeout in Makefile, the core step budget in dva.yml and
the local diagnostic output in tools/internal/cimetrics. The cause of the observed
delay remains unknown.
