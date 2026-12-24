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

### Cause found on 2026-12-23

The launchd job that drains the queue ran with `ProcessType` `Background`. macOS then
clamps every child process. In temporary launchd jobs on the same host, a hash loop took
2.5 to 2.8 seconds instead of 0.4, 60 `git --version` processes took 4.2 to 4.8 seconds
instead of about 1, and creating six small repositories took 8.5 to 9.1 seconds instead
of 1.6 to 2.0. `internal/cirun` starts many Git processes, and its top-level tests grew
from 278 on 6bd08c21 (144 seconds) to 586. The hosted job finishes the package in 116
seconds with one processor. The recorded managed runs since 2026-12-17 also show the other
packages two to three times slower, so no single test explains the timeout.

The setting is in the workstation configuration repository, which changes it to `Standard`
with `Nice` 10. The budgets here stay unchanged. Close this card when a managed `core` or
`full` run passes the unit step after that change is installed.

### Correction after the managed run on 2026-12-23

That cause was real but not sufficient. With the new launchd setting installed, `core`
request 20261223T073803Z-84cbaac0 on 6bd0810b (attempt 5976c790971b620b183d72a46db3ebb8)
still failed. The unit step ended after 349 seconds, down from 507 to 761 seconds in earlier
`full` runs, because `internal/cirun` reached its five-minute limit at 300.5 seconds. It was
near the end of the package in source order, and no assertion failed, so it was slow and not
hung. Two costs remain in the package:

- Tests that start many Git processes are about eight times slower on that host than on the
  hosted runner. `TestQueueConfiguredReplacement` took 15.3 seconds there and 1.8 hosted.
  Nearly every test ran one at a time.
- A re-executed `go test -race` helper sleeps one second at exit. A small race binary took
  1.08 seconds to exit, and 9 milliseconds with `GORACE=atexit_sleep_ms=0`.

`TestMain` now clears the host environment once and removes that sleep for helpers that
inherit its environment, and the slowest Git-heavy intake tests run in parallel. Tests that change process-wide state stay
sequential. The budgets stay unchanged.

### Managed run on 2026-12-23 passed with little room

`core` request 20261223T130426Z-55cd4772 on 039d08e5 (attempt 817c33f2586ee1423b70f279d57cb474)
passed, but `internal/cirun` took 284.9 of its 300 seconds. That meets the closing condition
above and is too close to the limit to call this fixed. Tests that still ran one at a time fell
from 230 to 206 seconds. The 15 parallel tests gained almost nothing in wall time; the cause of
that is not known.

One cost explains why Git-heavy tests are slow on that host only. `/usr/bin/git` on macOS is a
relay that starts the Git of the active developer directory. On this host `git rev-parse` took
15.6 milliseconds through the relay and 7.3 directly, and `git commit` 30 and 21. `TestMain` now
puts that directory just before `/usr/bin` in `PATH`, and 34 more tests that change no
process-wide state and assert no timing run in parallel. The effect on the managed host is not
measured yet.

Close this card when a managed `core` or `full` run finishes `internal/cirun` in 240 seconds or
less, which leaves a fifth of the limit free. This replaces the closing condition above.

## Expected vs Actual

### F1 Queued core stopped before build

Core should complete the unit suite and reach build within its declared budgets.
Instead test ended with timed_out after 420.147 seconds at step 9 of 10.
The queue result reports one failed step. Unfinished events alone cannot establish
which test caused the delay. Preserve the local output privacy contract during diagnosis.

## 소유권 — 이 저장소다

DVA owns the package timeout in Makefile, the core step budget in dva.yml and
the local diagnostic output in tools/internal/cimetrics. The job priority belongs to
the workstation configuration, as recorded above.
