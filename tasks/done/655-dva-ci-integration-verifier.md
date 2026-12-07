---
id: TASK-655
title: "Integrate on CI success through a declared integration-ci-verifier"
type: feature
priority: P2
effort: M
status: done
quality-review: conditional
quality-review-evidence: "card ## 완료 기록 (Claude Opus 5.5 subagent review FAIL then PASS on 523a621a; hardening 964a07b1 integrated by user approval as aac69e56; first CI-evidence integration 72828bc7 on 6a56779a)"
created: 2026-12-07
---

## Summary

DVA declared only a judgment runner, so under the default `ci-or-review`
policy every unit, docs-only included, needed an independent AI review or a
user approval to integrate. ce-agent-kit `docs/10-ce-cli/48-trunk-authorization.md`
lets a target declare `integration-ci-verifier`; `ce task run-finish
--verification-evidence ID` then integrates on CI success alone.

Declare `.ce/readiness/ci-evidence` (launcher for `go run ./tools/cievidence
check`). `tools/cievidence run` observes the latest GitHub Actions push run of
`.github/workflows/ci.yml` for the source SHA, requires every job of its latest
attempt to have succeeded and `commit-subjects`, `lint`, `test` to be present,
and stores a v3 record with `ce task gate-evidence`. `check` re-queries GitHub,
builds the expectation from the target's `.ce/readiness/ci-evidence.json`, and
lets `ce validate gate-evidence` compare. Both refuse when the source does not
descend from the target, or when the candidate changes a path in the policy's
`protectedPaths`: `.ce/`, `.github/`, the lint, release, gz-git and mise configs,
every name GNU make reads (`GNUmakefile`, `makefile`, `Makefile`), `go.mod`,
`go.sum`, `go.work`, `go.work.sum`, the `scripts/` files `ci.yml` runs, and each
`tools/` directory that `ci.yml` or its make targets run (with `tools/internal/`
and the verifier itself). Paths are compared after Unicode simple case folding, so
a case variant is refused too; entries are restricted to `[A-Za-z0-9._/-]`, which
makes folding also cover NFC. Such units still integrate by review. Neither runs a
test or a CI job.

The protected paths are defence in depth over check definitions and build
resolution, not a proof that checks are unchanged. Gate tools also import product
packages (for example `internal/config`), so the CI route attests only that the
required CI passed on the exact candidate. Whether a candidate weakened a check
through shared code is for independent review or a human full run to judge, as
ce-agent-kit `docs/10-ce-cli/48-trunk-authorization.md` "확대된 후보" describes.

The board's `policy:integrate-after-review-pass` still requires a review PASS
before the autonomous loop integrates; changing it is a user decision and is
out of scope here.

## Completion Criteria

- [x] The target declares the CI verifier | verify: `/usr/bin/grep -qx "integration-ci-verifier: .ce/readiness/ci-evidence" .ce/task-runtime.yaml`
- [x] The policy names the forge-required jobs | verify: `/usr/bin/grep -q "\"requiredJobs\": \[\"commit-subjects\", \"lint\", \"test\"\]" .ce/readiness/ci-evidence.json`
- [x] The routing doc explains producing and checking CI evidence | verify: `/usr/bin/grep -q "## CE 통합 CI 증거" docs/ci-event-routing.md`
- [x] A unit integrates with --verification-evidence and no review | verify: human — after branch CI succeeds, run `go run ./tools/cievidence run` for a docs-only unit, then `ce task run-finish --verification-evidence ID`

## 완료 기록

- 리뷰: Claude Opus 5.5 subagent 1차 FAIL(macOS `/var` symlink 임시 경로), 수정 뒤 2차 PASS(523a621a).
- 보강: 빌드 해석 파일을 보호 목록에 넣고 보증 주장을 좁힌 964a07b1은 3차 리뷰 없이 사용자 승인("보강 후 승인 통합 (권장)")으로 통합했다. 통합 head는 aac69e56이다. 그래서 `quality-review`는 `conditional`이다.
- 실제 동작: docs-only 단위 `dva-board-ci-evidence-route`(6a56779a)를 `go run ./tools/cievidence run`으로 만든 근거 72828bc7과 `ce task run-finish --verification-evidence`로 리뷰·승인 없이 통합했다.
- 테스트: 미검증(테스트 미실행). 단위 테스트(fold·plainPaths·privateTempDir)는 아직 없다.
