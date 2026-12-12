---
id: TASK-644
title: "Make dev the default dva ci profile"
type: feature
priority: P2
effort: S
status: done
delivered-by: 78d2ae90
quality-review: pass
quality-review-evidence: "Independent done-review by codex-subagent /root/dva_completion on e6f1f477, 2026-12-13, PASS. See Verification evidence."
created: 2026-12-07
---

## Summary

A bare `dva ci` ran `commit`, while the portable CI contract and the
ce-agent-kit verification policy name `dev` as the fast edit-loop profile an
agent reaches for first. Make `dev` the default profile name for `dva ci`,
`--plan`, `--dry-run`, `--lookup` and `--queue` intake, keep the commit
profile's hard budget caps (5m warning, 10m limit) bound to the name `commit`,
and keep `--static-only` unchanged (it runs the fixed static provider and does
not read a profile).

A project that declares no `dev` fails visibly instead of falling back: the
error names the declared profiles and says `dev` is the implicit default. Every
undefined-profile error now lists the declared names. A portfolio survey on
2026-12-07 found about 45 repositories that declare `commit` but not `dev`, and
no script or hook that calls a bare `dva ci`; callers already name a profile.

Pre-existing, not changed here: CHANGELOG.md is over its size-limit exemption
ceiling on develop (110714 bytes before this change); its documented trigger is
archiving at release.

## Completion Criteria

- [x] Default profile is dev | verify: `/usr/bin/grep -q "DefaultCIProfileName = .dev." internal/config/ci.go` (observed: 2026-12-13)
- [x] Commit caps stay on the commit name | verify: `/usr/bin/grep -q "name == commitCIProfileName && profileTimeout" internal/config/ci.go` (observed: 2026-12-13)
- [x] No hard-coded commit default remains in ci, queue or intake | verify: `! /usr/bin/grep -n -E "(profile|profileName|name) :?= .commit." internal/cli/ci.go internal/cli/ci_queue.go internal/cirun/request_intake.go` (observed: 2026-12-13)
- [x] Undeclared default names the declared profiles | verify: human — TestResolveCIProfileUndeclaredDefaultNamesDeclared passes in branch CI
- [x] Docs and skill describe the dev default | verify: `/usr/bin/grep -q "생략 기본값은 .dev.다" docs/ci-lifecycle.md` (observed: 2026-12-13)

## Verification evidence

Implementation 78d2ae90 and 4bf9ab76. The default is dev, commit caps remain name-bound, and the queue and intake do not set a commit default. GitHub Actions run 48992415534, job 150691327799 on a473feba passed TestResolveCIProfileUndeclaredDefaultNamesDeclared and TestCIPlanWithoutProfileUsesDevDefault.
