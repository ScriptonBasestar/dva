---
id: TASK-655
title: "Integrate on CI success through a declared integration-ci-verifier"
type: feature
priority: P2
effort: M
status: todo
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

- [ ] The target declares the CI verifier | verify: `/usr/bin/grep -qx "integration-ci-verifier: .ce/readiness/ci-evidence" .ce/task-runtime.yaml`
- [ ] The policy names the forge-required jobs | verify: `/usr/bin/grep -q "\"requiredJobs\": \[\"commit-subjects\", \"lint\", \"test\"\]" .ce/readiness/ci-evidence.json`
- [ ] The routing doc explains producing and checking CI evidence | verify: `/usr/bin/grep -q "## CE 통합 CI 증거" docs/ci-event-routing.md`
- [ ] A unit integrates with --verification-evidence and no review | verify: human — after branch CI succeeds, run `go run ./tools/cievidence run` for a docs-only unit, then `ce task run-finish --verification-evidence ID`
