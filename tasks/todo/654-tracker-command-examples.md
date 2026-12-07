---
id: TASK-654
title: "tracker: command provider examples for CE, bd and task_manager"
type: feature
priority: P2
effort: S
exec-tier: standard
status: todo
depends-on: ["648-tracker-adapter-command.md"]
created: 2026-12-07
---

## Summary

Slice (h) of [docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md).
Ships `command` provider examples for CLI trackers named by the user: the CE task
board, bd (beads) and task_manager. These are configuration only; the DVA binary
gains no dependency on any of them.

- `examples/tracker/<tool>.yml` per tool, each mapping find, create, comment,
  status (and reopen where the tool supports it) to the protocol in
  [adapters and command protocol](../../docs/76-issue-tracker-adapters.md#command-어댑터).
  Where a tool cannot read the stdin request or print the response document
  directly, the example uses a small wrapper script under `examples/tracker/`.
- CE: create through `ce task new issue` with `--origin-key` set to the
  idempotency key, so duplicate creation is refused natively.
- Each example is verified against the installed tool's `--help` and one dry
  exchange in a scratch board, with the tool version recorded in the card. A tool
  that is not installed or cannot meet the contract gets no example; the card
  records why instead of shipping an unverified one.

Depends on TASK-648. Grades: implementation standard; independent review standard.

## Completion Criteria

- [ ] The CE example creates issues with origin-key set to the idempotency key | verify: `/usr/bin/grep -q "origin-key" examples/tracker/ce.yml`
- [ ] Every shipped example passes dva validate | verify: human — dva validate on each examples/tracker file, output recorded in the card
- [ ] Each shipped example was exercised against the installed tool, with tool version and exchange recorded, and each omitted tool has a recorded reason | verify: human — read the card Outcome section
