---
id: TASK-646
title: "Make DVA's dev profile static and move affected tests to affected"
type: refactor
priority: P2
effort: S
status: todo
created: 2026-12-07
---

## Summary

DVA's own `dev` profile ran `affected-test` (changed packages and their reverse
test dependencies) between the static checks and the build. Since TASK-644 a
bare `dva ci` runs `dev`, and on development hosts agents run only build,
compile, lint, format and static checks (devenv ADR-0011). So the edit-loop
default must not start tests.

`dev` keeps the static steps (format, check-generate, docs, vet, archcheck,
lint-preflight, commit-subjects, build). The test step moves unchanged to a new
`affected` profile (`DVA_BASE=<source-ref> dva ci affected`). The check stays
named `dev-test` because `internal/ciretry` and `tools/internal/cimetrics` key
retry evidence on that check name. docs/ci-commit-pilot.md names the new
profile for the task-branch-push row.

## Completion Criteria

- [ ] dva.yml declares an affected profile | verify: `/usr/bin/grep -q "^    affected:$" dva.yml`
- [ ] The pilot doc runs affected on task branch push | verify: `/usr/bin/grep -q "dva ci affected" docs/ci-commit-pilot.md`
- [ ] dev has no test step and affected keeps the dev-test check | verify: human — read dva.yml ci.profiles.dev and .affected
