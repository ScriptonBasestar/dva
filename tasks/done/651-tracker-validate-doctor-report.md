---
id: TASK-651
title: "tracker: report dva validate and dva doctor problems"
type: feature
priority: P2
effort: S
exec-tier: standard
status: done
depends-on: ["648-tracker-adapter-command.md"]
created: 2026-12-07
quality-review: pass
quality-reviewed-at: 2027-01-02
quality-review-evidence: "Independent review PASS, integrated on develop 423e7cad. Full develop CI passed in GitHub Actions run 53155188061 (423e7cad)."
---

## Summary

Slice (e) of [docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md).
Adds `dva validate --report[=preview]` and `dva doctor --report[=preview]` with the
same two-key rule and dedupe model as CI reporting. One item per problem, keyed by
the fingerprint rows for `validate` and `doctor` in
[config and dedupe](../../docs/76-issue-tracker-config.md#fingerprint).

- validate: errors always; warnings only with `events.validate.include_warnings`;
  suppressed warnings (docs/56) are never reported.
- doctor: failed checks; the doctor exit code keeps its current advisory and
  `--strict` semantics regardless of tracker outcome.
- Payload: only the allowlisted fields of
  [the text processing contract](../../docs/76-issue-tracker-redaction.md); the
  validate message or doctor finding is sent only with the event's
  `include_message`, through the fail-closed excerpt path.
- `limits.max_items_per_run` caps sends; overflow is reported as `skipped: limit`.
- `--json` documents gain a `tracker` object; text output prints a stderr summary.

Depends on TASK-648. Grades: implementation standard; independent review standard.

## Completion Criteria

- [x] doctor accepts --report and --report=preview | verify: `/usr/bin/grep -q "\"report\"" internal/cli/doctor.go`
- [x] validate accepts --report and --report=preview | verify: `/usr/bin/grep -q "\"report\"" internal/cli/validate.go`
- [x] validate reports errors, reports warnings only with include_warnings, and never reports suppressed warnings | verify: human — the validate report tests pass in branch CI
- [x] doctor reports failed checks and its exit code under default and --strict is unchanged by any tracker outcome | verify: human — the doctor report tests pass in branch CI
- [x] Without include_message a validate message or doctor finding holding a known secret contributes no byte to the payload; with it, a message whose secret masking misses (masking disabled in the test) is replaced whole by `excerpt withheld` | verify: human — the validate and doctor payload tests pass in branch CI
- [x] max_items_per_run caps sends and the overflow is listed as skipped: limit | verify: human — the limit tests pass in branch CI
- [x] The validate and doctor --json documents carry the tracker object without changing existing keys | verify: human — the JSON shape tests pass in branch CI

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Open: `dva validate` JSON with and without `--report` is not compared
   value by value.
2. 2027-01-02: Closed the open clause with `TestGapValidateReportOnlyAddsTheTrackerObject`, which
   compares the whole JSON document with and without `--report`. Full develop CI passed in
   GitHub Actions run 53155188061 (`423e7cad`).
