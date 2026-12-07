---
id: TASK-648
title: "tracker: adapter contract, dedupe engine and command adapter"
type: feature
priority: P2
effort: M
exec-tier: strong
status: todo
depends-on: ["647-tracker-config-preview.md"]
created: 2026-12-07
---

## Summary

Slice (b) of [docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md).
Defines the Go adapter contract, the shared dedupe engine and the `command`
adapter, and adds `dva tracker check`. After this slice any CLI tracker can be
driven from dva.yml alone; the reporting entry points come in slices d and e.

Contract owner: [adapters and command protocol](../../docs/76-issue-tracker-adapters.md)
(operations, item shape, error kinds, timeouts, retry and idempotency rules,
stdin/stdout JSON) and the dedupe table in
[config and dedupe](../../docs/76-issue-tracker-config.md).

Scope:

- `internal/tracker`: `Adapter` interface (check, find, create, comment, reopen,
  status), `Item`, typed error kinds, the engine that runs find → create/comment/
  reopen per the dedupe table, re-finds after create and reports duplicate open
  items as a warning, and never closes an item.
- Idempotency key per create attempt, not per fingerprint: `<fingerprint>:0`
  when find returned nothing, `<fingerprint>:<12 hex of sha256 over the sorted
  closed ids>` when only closed items exist. A create item with
  `"existing": true` is treated as the found open item (on_open applies). A
  re-find that misses the created item is an `invalid` error; an adapter that
  declares an index-lagged find confirms through `status(id)` instead.
- `command` adapter: argv templates without a shell, the four placeholders only,
  title and body on stdin only, child environment limited to PATH, HOME, LANG and
  `command.env`, 1 MiB stdout cap, last 4 KiB of redacted stderr in errors,
  process-group kill on timeout, `fingerprint` mismatch items dropped.
- `internal/cli`: `dva tracker check` (non-zero on configuration, missing token
  variable or auth failure; writes nothing).
- A fake tracker CLI under testdata drives the engine end to end.

Depends on TASK-647. Grades: implementation strong (protocol, process control and
redaction boundaries); independent review strong.

## Completion Criteria

- [ ] internal/tracker declares the Adapter interface with check, find, create, comment, reopen and status | verify: `/usr/bin/grep -rq "type Adapter interface" internal/tracker`
- [ ] The engine follows the dedupe table of docs/76-issue-tracker-config.md for one open, several open, closed-only and no match, under both on_open and both on_closed values, and never calls a close operation | verify: human — the engine table tests pass in branch CI against the fake adapter
- [ ] The idempotency key changes once the previous item is closed, so a recurrence after closing is never bound to the closed item; an existing: true create result follows on_open; a re-find that misses the new item is an invalid error | verify: human — the idempotency-key and existing-item engine tests pass in branch CI
- [ ] create and comment are never retried; find, status and check retry once on unavailable or rate_limited; each operation honours its timeout | verify: human — the retry and timeout tests pass in branch CI
- [ ] The command adapter runs argv without a shell, passes title and body only on stdin, limits the child environment to PATH, HOME, LANG and command.env, drops items whose fingerprint differs, and maps exit, JSON error and timeout to the documented kinds | verify: human — the command adapter tests pass in branch CI using the testdata fake CLI
- [ ] dva tracker check exits non-zero for a missing block, a missing token variable and an auth failure, prints no token value, and performs no write | verify: human — the check command tests pass in branch CI
- [ ] USAGE.md documents provider command and dva tracker check | verify: `/usr/bin/grep -q "dva tracker check" USAGE.md`
