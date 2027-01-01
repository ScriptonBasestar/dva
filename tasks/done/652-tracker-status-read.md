---
id: TASK-652
title: "tracker: read linked item status in reports"
type: feature
priority: P2
effort: S
exec-tier: standard
status: done
depends-on: ["648-tracker-adapter-command.md", "650-tracker-ci-failure-report.md"]
created: 2026-12-07
quality-review: pass
quality-reviewed-at: 2027-01-02
quality-review-evidence: "Independent review PASS, integrated on develop 423e7cad. Full develop CI passed in GitHub Actions run 53155188061 (423e7cad)."
---

## Summary

Slice (f) of [docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md).
Reads linked item state: `dva tracker status [--run <id> | --fingerprint <fp>]
[--json]` and `dva ci status --with-tracker`.

- Lookup order: item id recorded in the receipt `tracker` field → adapter
  `status`; otherwise find by fingerprint (another machine may have filed it).
- Output per item: fingerprint, id, url, open/closed, and the receipt's last
  outcome. Adapter errors are shown per item and do not hide the other items.
- `dva ci status` without `--with-tracker` keeps its contract: it reads neither
  the current config nor secrets, and shows only the recorded outcome. With it,
  the `tracker` block comes from the current config at the receipt's `Root`,
  chosen by the ownership rule; a missing block is a one-line warning and the
  exit code is unchanged. `dva tracker status` exits non-zero on a missing block
  or an adapter error.

Depends on TASK-648, and on TASK-650 for the receipt `tracker` field it reads.
Grades: implementation standard; independent review standard.

## Completion Criteria

- [x] dva tracker status supports --run, --fingerprint and --json | verify: `/usr/bin/grep -rq "fingerprint" internal/cli/tracker_status.go`
- [x] Status uses the receipt's recorded id first and falls back to find by fingerprint | verify: human — the status lookup tests pass in branch CI
- [x] dva ci status without --with-tracker reads no config and no token variable; with it, it uses the tracker block owning the receipt's Root and shows id, url and open or closed per linked item, warning without changing the exit code when no block exists or when Root is outside the current checkout, its declared subprojects and the --root values | verify: human — the ci status tests pass in branch CI
- [x] One item's adapter error is shown for that item and the others still render | verify: human — the partial-failure status test passes in branch CI
- [x] USAGE.md documents dva tracker status and --with-tracker | verify: `/usr/bin/grep -q "with-tracker" USAGE.md`

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Open: the item id in `ci status --with-tracker`; no token read without the
   flag; the missing-block case through the command.
2. 2027-01-02: Closed the open clauses with `TestGapCIStatusShowsTheItemID`,
   `TestGapCIStatusNeedsNoTokenWithoutTheFlag` and
   `TestGapCIStatusWarnsOnceWithoutATrackerBlock`. That no token variable is read without the
   flag also rests on `TestCIStatusReadsNoConfigWithoutTheFlag`: the variable names come only
   from that config. Full develop CI passed in
   GitHub Actions run 53155188061 (`423e7cad`).
