---
id: TASK-642
title: "Move the CE-declared readiness runner under .ce/readiness"
type: refactor
priority: P2
status: done
delivered-by: 592fb8f7
quality-review: pass
quality-review-evidence: "Independent done-review by codex-subagent /root/dva_completion on fd3df413, 2026-12-13, PASS. See Verification evidence."
created: 2026-12-07
---

## Summary

ce-agent-kit ADR-0247 puts the runners CE declares and runs under `.ce/`, because
gz-git no longer reads `.gz-git/readiness/`. Move the judgment launcher
`.gz-git/readiness/check` to `.ce/readiness/check`, re-copied from ce-agent-kit
`templates/readiness/check` (the old launcher differs from it only in the first
comment, which now reads "CE readiness json-v1"). Point `.ce/task-runtime.yaml`,
the `.gz-git.yaml` comment and docs/ci-lifecycle-adoption.md at the new path, and
extend the `.ce/` ignore rule to track `.ce/task-runtime.retired.yaml` and
`.ce/readiness/`. Dated records (docs/65 options analysis, the familybook
dogfood log, task cards) keep the old path, and
tools/familybook-readiness-landed.sh observes familybook-devbox's runner, not
this repository's, so it is left alone.

## Completion Criteria

- [x] Live references use .ce/readiness/ | verify: human — old path only in dated records

## Verification evidence

On 2026-12-13, inspected implementation 592fb8f7 at a23e35a5.
The tracked executable .ce/readiness/check is the declared judgment runner.
The workspace configuration comment, lifecycle adoption guide and ignore
exceptions agree. The previous path remains in historical records and in
tools/familybook-readiness-landed.sh, which inspects Familybook, not DVA.
