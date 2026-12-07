---
id: TASK-652
title: "tracker: read linked item status in reports"
type: feature
priority: P2
effort: S
exec-tier: standard
status: todo
depends-on: ["648-tracker-adapter-command.md"]
created: 2026-12-07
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
  the current config nor secrets, and shows only the recorded outcome.

Depends on TASK-648. Grades: implementation standard; independent review standard.

## Completion Criteria

- [ ] dva tracker status supports --run, --fingerprint and --json | verify: `/usr/bin/grep -rq "fingerprint" internal/cli/tracker_status.go`
- [ ] Status uses the receipt's recorded id first and falls back to find by fingerprint | verify: human — the status lookup tests pass in branch CI
- [ ] dva ci status without --with-tracker reads no config and no token variable; with it, it shows id, url and open or closed per linked item | verify: human — the ci status tests pass in branch CI
- [ ] One item's adapter error is shown for that item and the others still render | verify: human — the partial-failure status test passes in branch CI
- [ ] USAGE.md documents dva tracker status and --with-tracker | verify: `/usr/bin/grep -q "with-tracker" USAGE.md`
