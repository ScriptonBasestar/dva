---
id: TASK-650
title: "tracker: report dva ci failures with dedupe"
type: feature
priority: P2
effort: M
exec-tier: standard
status: done
depends-on: ["648-tracker-adapter-command.md"]
created: 2026-12-07
quality-review: pass
quality-reviewed-at: 2027-01-02
quality-review-evidence: "Independent review PASS, integrated on develop 423e7cad. Full develop CI passed in GitHub Actions run 53155188061 (423e7cad)."
---

## Summary

Slice (d) of [docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md).
Wires CI failure reporting: `dva ci <profile> --report[=preview]` sends one item
per failed step (or the profile deadline) of a profile listed in
`tracker.events.ci_failure.profiles`, using the engine from TASK-648.

Rules owned by the design doc ("실패 의미론"): reporting runs after the verdict,
the receipt write and the CI lock release, outside the profile timeout; busy,
skipped and fail-fast-cancelled steps are not failures; the CI exit code is never
changed by a tracker outcome; outcomes go to an optional receipt `tracker` field
and to stderr (`tracker.errors[]` in --json). Both keys are required to send: the
event enabled in dva.yml and `--report` on the invocation. `--project` uses the
child's block, `--subproject` the root's with the subproject in the fingerprint.

`--report` on a profile not listed in `events.ci_failure.profiles` prints
"profile not listed in tracker events" and contacts nothing.

Payload: only the allowlisted fields of
[the text processing contract](../../docs/76-issue-tracker-redaction.md) (I1).
Free text leaves only through its fail-closed excerpt path, and both excerpts
are off by default. Message excerpt: only with `ci_failure.include_message`,
the first line of the step `error`. Log excerpt: only when
`log_excerpt.max_lines > 0`, the last N lines of the run log (one file per run,
steps interleaved), labelled "run log tail (all steps)", redacted and
path-rewritten over the whole log before the cut, not normalised, capped. An
excerpt in which the remaining-secret check finds a known secret is replaced
whole by `excerpt withheld`.

Depends on TASK-648. Grades: implementation standard; independent review strong
(verdict invariance and secret handling).

## Completion Criteria

- [x] dva ci accepts --report and --report=preview | verify: `/usr/bin/grep -rq "\"report\"" internal/cli/ci.go`
- [x] A failed profile with the event enabled and --report creates or comments per the dedupe table; without --report, with the event disabled, or for a profile not listed in the event, nothing is contacted | verify: human — the ci report tests pass in branch CI against the fake command adapter
- [x] The CI exit code and receipt status are identical with a tracker success, a tracker error and no tracker block | verify: human — the verdict-invariance tests pass in branch CI
- [x] Reporting runs after the receipt write and lock release and outside the profile timeout; busy, skipped and cancelled steps are not reported | verify: human — the ordering and exclusion tests pass in branch CI
- [x] The receipt carries the optional tracker field with per-item outcome, id and url, and older receipts without it still load | verify: human — the receipt compatibility tests pass in branch CI
- [x] By default (include_message false, max_lines 0) the payload carries only allowlisted fields: a step error and step output that hold a known secret contribute no byte to it | verify: human — the ci payload allowlist tests pass in branch CI with a secret in the step error and output
- [x] With both excerpts enabled, an excerpt whose step output holds a base64-shifted secret that masking misses (masking disabled in the test) is replaced whole by `excerpt withheld` while the other fields are still sent; an excerpt with no detected secret is sent redacted and capped; no partial excerpt is ever sent | verify: human — the ci excerpt fail-closed tests pass in branch CI
- [x] When the excerpt's first line falls inside a multi-line known secret (a PEM block in the step output), no 8-byte-or-longer line of that secret appears in the excerpt, and line numbers in the excerpt are not normalised | verify: human — the excerpt-cut tests pass in branch CI
- [x] docs/53-ci-profiles.md links the tracker design for --report | verify: `/usr/bin/grep -q "76-issue-tracker-design.md" docs/53-ci-profiles.md`
- [x] PRODUCT.md "Key Capabilities" gains an issue-reporting line that names CI failure reports to a configured issue tracker and links the tracker design, added only with this card's implementation | verify: `/usr/bin/awk '/^## /{s=($0=="## Key Capabilities")} s&&/76-issue-tracker-design\.md/{m=1} END{exit !m}' PRODUCT.md`

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Open: a run without `--report`; a comment on recurrence; the three-way
   verdict comparison; send order after receipt and lock; independence from the profile
   timeout; default excerpt settings on the CI path; a base64-shifted secret in step output;
   line numbers in the log excerpt.
2. 2027-01-02: Closed the open clauses with the `TestGapCI...` tests in
   `internal/cli/tracker_report_gaps_test.go` and `TestShiftedBase64SecretWithholdsOnlyTheLog`.
   The key-block test does not cut the masked log; the corpus case `mask-pem-tail-cut.json`
   covers the cut. Full develop CI passed in
   GitHub Actions run 53155188061 (`423e7cad`).
