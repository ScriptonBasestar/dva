---
id: TASK-645
title: "Show the effective budget kind in dva ci --plan"
type: feature
priority: P3
effort: S
status: todo
created: 2026-12-07
---

## Summary

## Summary

`ci.profiles.<name>.kind` picks the budget defaults a profile inherits, and a
standard profile name (dev, unit, integration, test, e2e, full; audit implies
full) implies the kind when none is declared. Nothing showed which kind a
profile resolved with or why: a reader of `--plan` saw only `kind` as declared
(often empty) and had to know the name rule. Report `budget_kind` (`kind`,
`source`: project, name or empty) in `dva ci <profile> --plan --json`.

The inference moves into `config.EffectiveCIKind`, used by both the budget
resolver and the plan output. The resolved profile is not changed, so the
queue's resolved-profile digest (internal/cirun/queue.go) and request keys stay
the same across versions.

## Completion Criteria

- [ ] Kind inference has one owner | verify: `/usr/bin/grep -q "func EffectiveCIKind" internal/config/ci_budget.go`
- [ ] Plan output carries budget_kind | verify: `/usr/bin/grep -q "json:\"budget_kind\"" internal/cli/ci_plan.go`
- [ ] Kind sources are covered | verify: human — TestEffectiveCIKind and the plan test pass in branch CI
- [ ] Budget doc explains budget_kind | verify: `/usr/bin/grep -q "reports .budget_kind." docs/ci-budget.md`
