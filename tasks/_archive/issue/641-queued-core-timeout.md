---
id: ISSUE-641
title: "Queued core reaches the five-minute limit of internal/cirun in focus hours"
type: bug
priority: P1
origin-key: "dva/core-timeout-observation/388bbbde"
status: done
ownership: local
severity: medium
discovered-in: "DVA core queue result 20261216T013932Z-8d1315b4"
discovered-at: 2026-12-17
created: 2026-12-17
resolution: fixed
resolved-at: 2026-12-24T07:28:51Z
resolution-summary: "Resolved as fixed."
---

## Summary

A queued `core` or `full` run on the workstation can fail its unit step because `internal/cirun`
reaches the five-minute limit Go gives each package. No assertion fails.

From 09:00 to 16:00 KST the schedule caps heavy work at two workers, so each of two parallel
steps gets one processor and parallel tests do not overlap. Only less total work helps then.
Most of the work is starting Git processes.

## Reproduction

`core` request 20261224T022542Z-581307db on 37244499, started 11:32 KST with one worker:
`internal/cirun` stopped at 300.8 seconds with ten tests unfinished. Request
20261223T130426Z-55cd4772 on 039d08e5, started 22:15 KST with two workers, passed at 284.9.

## Expected vs Actual

Expected: a managed `core` or `full` run that starts between 09:00 and 16:00 KST finishes
`internal/cirun` in 240 seconds or less. Close this card then.

Actual: it needed about 310 seconds with one worker. After abad2221, which starts fewer Git
processes per queue submission and reuses test repositories, `core` request
20261224T063908Z-5159be7d started at 15:48 KST with one worker, passed, and finished
`internal/cirun` in 201.9 seconds. The limits and the schedule are unchanged.

## 소유권 — 이 저장소다

DVA owns the package, its tests and the limits.
