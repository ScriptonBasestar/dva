---
id: ISSUE-645
title: "A stalled console fails a passing CI step"
type: bug
priority: P1
effort: S
exec-tier: strong
status: review
ownership: local
severity: medium
discovered-in: "ce-agent-kit dva ci full --fresh, CI c49a8eb8d9e6b584b1b8c9ad8ac43620, 2026-12-23"
discovered-at: 2026-12-23
created: 2026-12-23
---

## Summary

`dva ci` wrote step output to the run log and the console in one synchronous writer. When the console
stopped reading, the step's output copier blocked with it. If the child then exited 0, `os/exec` waited its
one second `WaitDelay` and returned `exec.ErrWaitDelay`, so a passing step was recorded as failed and its
siblings were canceled. Progress lines stopped too, and output still in the pipe was lost.

Observed in the run named above: `test-verification-tools` failed with `exec: WaitDelay expired before I/O
complete`. Progress is due every 30 seconds, but the lines jump from 4m0s to 5m29s and then 5m44s. The step's
`last_output_at` is 08:44:56.96 and it finished at 08:45:11.05, although `WaitDelay` is one second: Go waits
for a copier blocked in a write even after that timer. What stalled the console was not established.

## Reproduction

1. Run a profile whose step prints and exits 0, with an output writer that accepts the dispatch line and then
   blocks for more than one second on the step's own output.
2. Before the fix the step cannot finish until the writer is released, and then fails with `ErrWaitDelay`.

## Expected vs Actual

- Expected: The step verdict depends on the step. A slow console only delays the end of the run.
- Actual: The step fails, its siblings are canceled, and its last output is missing.

## Fix

The command gives the run an `outrelay.Relay` instead of the console. Its `Write` queues the output and
returns, so no step output waits for the console. The command waits for it only after the run has
settled its result and released its locks. `dva ci queue drain` does the same. `WaitDelay` is unchanged, and
`ErrWaitDelay` is still a failure: a descendant that keeps the pipe open is a separate, intended failure.

A returned console write error used to fail the step that was writing. It no longer reaches the run: `dva ci`
exits nonzero and keeps the run's status, and the drain keeps its exit code and reports the error in `detail`.
A closed pipe on stdout or stderr is one of these write errors since ISSUE-646.

An earlier attempt relayed the log to the console inside `cirun.Run` and failed two reviews. Waiting there
left every later judgement (direct-run classification, composition, queue drain) exposed to the stall.

## Completion Criteria

- [ ] A console stalled on a step's output leaves the run succeeded and loses no output | verify: `go test ./internal/cirun -run "^TestRelayedConsoleStallKeepsPassingRun$" -count=1`
- [ ] `dva ci` settles the run before it waits for the console | verify: `go test ./internal/cli -run "^TestCIRunSettlesBeforeAStalledConsole$" -count=1`
- [ ] A console write error fails the command, not the run | verify: `go test ./internal/cli -run "^TestCIConsoleErrorFailsTheCommandNotTheRun$" -count=1`
- [ ] A console write error keeps the drain's exit code | verify: `go test ./internal/cli -run "^TestQueueDrainKeepsItsExitCodeWhenTheConsoleFails$" -count=1`
- [ ] A descendant that keeps the output pipe open still fails its step | verify: `go test ./internal/cirun -run "^TestDescendantHoldingOutputPipeStillFailsStep$" -count=1`

## Review status

Implemented by b68ba99a. A source comparison on 2027-01-01 found the code and the named test for every
criterion. The tests were not run in that session, so the criteria stay unchecked.

## 소유권 — 이 저장소다

단계 실행은 DVA의 `internal/cirun`에, 콘솔 전달은 `internal/cli`에 있다. 호출한 프로젝트의 검사나 외부 실행기를
바꾸지 않고 이 저장소의 코드만 고치면 된다.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. The named tests exist and passed in that run. The boxes stay open because
   the task gate would rerun `go test` locally, which this development host does not allow.
