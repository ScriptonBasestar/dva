---
id: ISSUE-646
title: "A closed console pipe kills dva ci before it records a result"
type: bug
priority: P1
effort: S
exec-tier: strong
status: review
ownership: local
severity: medium
discovered-in: "review of ISSUE-645, internal/cli/ci.go console output"
discovered-at: 2026-12-23
created: 2026-12-23
---

## Summary

When the reader of `dva ci` output closes the pipe, the next console write ends the whole DVA process. Go turns
`EPIPE` on file descriptors 1 and 2 into a fatal `SIGPIPE`, and DVA does not handle that signal. The run stops
midway without a final result in its record. This predates ISSUE-645 and was found by reading the source; it
has not been reproduced.

## Reproduction

1. Run `dva ci full | head -1` with a profile whose steps keep printing after the first line.
2. Read the run with `dva ci logs <run-id>` and look for its final status.

## Expected vs Actual

- Expected: The run finishes, records its result, and the command reports that it could not write to the console.
- Actual: DVA is killed by `SIGPIPE` at the next console write, and the run has no final result.

## Fix

`dva ci` and `dva ci queue drain` catch SIGPIPE before they start work, so a write to a closed console returns
`EPIPE` instead of ending DVA. The relay of ISSUE-645 already keeps such an error out of the run and reports it
when the command ends. The signal is caught and not ignored, because child processes inherit an ignored signal
and pipelines inside CI steps would change. The handler stays until DVA exits: the last error message goes to
the same console. With `--json`, a failed document write no longer hides the run's own error.

Other commands keep the default SIGPIPE behaviour.

## Completion Criteria

The card had no criteria. These follow from Expected vs Actual. The tests were written but not run, so the
criteria stay unchecked.

- [ ] A closed console pipe lets the run settle, and the command exits 1 and reports the write error | verify: `go test ./internal/cli -run "^TestCISurvivesAClosedConsolePipe$/^stdout" -count=1`
- [ ] A closed stdout with `--json` keeps the run's own error | verify: `go test ./internal/cli -run "^TestCISurvivesAClosedConsolePipe$/^json" -count=1`
- [ ] A closed stderr keeps the drain's exit code and stop document | verify: `go test ./internal/cli -run "^TestCISurvivesAClosedConsolePipe$/^queue" -count=1`
- [ ] `dva ci full | head -1` records a final result | verify: human — run it, then read the run with `dva ci status`

## 소유권 — 이 저장소다

콘솔 쓰기와 신호 처리는 DVA의 `internal/cli`에 있다. 이 저장소의 코드만 고치면 된다.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. The three bound tests passed in that run; their boxes stay open because
   the task gate would rerun `go test` locally, which this development host does not allow.
   Open: the real `dva ci full | head -1` run.
