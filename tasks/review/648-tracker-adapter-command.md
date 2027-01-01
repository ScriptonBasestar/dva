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
  closed ids>` when only closed items exist.
- A create item with `"existing": true` is routed by its `state`: open → the
  on_open policy; closed → a "find omitted closed item" warning, the id joins
  the closed set, the key is recomputed and on_closed applies once; a second
  `existing` is a `protocol` error.
- Adapter contract fields from `check`: `find_states` must be `all` (find
  returns closed and archived items; otherwise `check` fails with `protocol`),
  and `find_consistency` is `immediate` or `lagged`. The create confirmation
  re-finds for `immediate` and calls `status(id)` for `lagged`; a missed item is
  an `invalid` error. A `lagged` adapter without `status` fails `check`.
- Oldest open item = `created_at` ascending (missing last), then `id` (numeric
  when both are decimal, else bytewise).
- `command` adapter: argv templates without a shell, the four placeholders only,
  title and body on stdin only, every stdin request carrying `project_key`,
  `fingerprint` and `label` with unused per-operation fields `null`, child
  environment limited to PATH, HOME, LANG,
  `command.env` and `command.secret_env`, the `check` document shape of the
  adapters doc, 1 MiB stdout cap, last 4 KiB of redacted stderr in errors,
  process-group kill on timeout, `fingerprint` mismatch items dropped.
- `internal/cli`: `dva tracker check` (non-zero on configuration, missing token
  variable or auth failure; writes nothing).
- A fake tracker CLI under testdata drives the engine end to end.

Depends on TASK-647. Grades: implementation strong (protocol, process control and
redaction boundaries); independent review strong.

## Completion Criteria

- [ ] internal/tracker declares the Adapter interface with check, find, create, comment, reopen and status | verify: `/usr/bin/grep -rq "type Adapter interface" internal/tracker`
- [ ] The engine follows the dedupe table of docs/76-issue-tracker-config.md for one open, several open, closed-only and no match, under both on_open and both on_closed values, and never calls a close operation | verify: human — the engine table tests pass in branch CI against the fake adapter
- [ ] The idempotency key changes once the previous item is closed, so a recurrence after closing is never bound to the closed item; an existing: true create result is routed by state (open follows on_open, closed warns, recomputes the key and follows on_closed once); a confirmation that misses the new item is an invalid error | verify: human — the idempotency-key and existing-item engine tests pass in branch CI, including a fake find that hides closed items
- [ ] check fails with protocol when the adapter does not declare find_states all, or declares lagged without a status operation; lagged adapters confirm through status | verify: human — the check contract tests pass in branch CI
- [ ] Several open items resolve to the same oldest item on every run by created_at then id | verify: human — the ordering tests pass in branch CI
- [ ] create and comment are never retried; find, status and check retry once on unavailable or rate_limited; each operation honours its timeout | verify: human — the retry and timeout tests pass in branch CI
- [ ] The command adapter runs argv without a shell, passes title and body only on stdin, limits the child environment to PATH, HOME, LANG, command.env and command.secret_env, drops items whose fingerprint differs, and maps exit, JSON error and timeout to the documented kinds | verify: human — the command adapter tests pass in branch CI using the testdata fake CLI
- [ ] dva tracker check exits non-zero for a missing block, a missing token variable and an auth failure, prints no token value, and performs no write | verify: human — the check command tests pass in branch CI
- [ ] USAGE.md documents provider command and dva tracker check | verify: `/usr/bin/grep -q "dva tracker check" USAGE.md`
