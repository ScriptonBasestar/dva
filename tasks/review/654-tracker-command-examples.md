---
id: TASK-654
title: "tracker: command provider examples for CE, bd and task_manager"
type: feature
priority: P2
effort: S
exec-tier: standard
status: review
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
  request's `idempotency_key`. `ce task new` searches every card (all zones,
  kind directories and the archive) for that key; one match of the same kind is
  returned with exit 0 and `"existing": true` and nothing is created, while
  several matches or a different kind are refused. `--severity` and
  `--discovered-in` are checked before the search, so the wrapper always passes
  both, also on a replay. The wrapper passes
  `existing` through to the response item. Because the key carries the closed-id
  hash (adapters doc, 멱등성), a recurrence after a card is closed gets a new key
  and a new card instead of the archived one.
- Every wrapper's `find` must return items in all states. The CE wrapper
  searches the same scope `--origin-key` searches (all zones, kind directories
  and the archive), maps done or archived cards to `closed`, and its `check`
  declares `find_states: all` and its `find_consistency`. A tool whose find
  cannot see closed items gets no
  example.
- Each example is verified against the installed tool's `--help` and one dry
  exchange in a scratch board, with the tool version recorded in the card. A tool
  that is not installed or cannot meet the contract gets no example; the card
  records why instead of shipping an unverified one.

Depends on TASK-648. Grades: implementation standard; independent review standard.

## Completion Criteria

- [x] The CE example creates issues with origin-key set to the idempotency key | verify: `/usr/bin/grep -rq "origin-key" examples/tracker` (observed: 2027-01-01)
- [ ] The CE wrapper's find returns the archived first card as closed, its check declares find_states all and a find_consistency value, it maps "existing": true to the response item, and a recurrence after the first card is archived creates a second card | verify: human — the recorded scratch-board exchange in the card Outcome section
- [x] Every shipped example passes dva validate | verify: human — dva validate on each examples/tracker file, output recorded in the card
- [ ] Each shipped example was exercised against the installed tool, with tool version and exchange recorded, and each omitted tool has a recorded reason | verify: human — read the card Outcome section

## Outcome

Recorded 2027-01-01.

### Tools

| Tool | Version | Result |
|---|---|---|
| CE task board | ce 0.12.0 (commit `87a04ea8`) | `examples/tracker/ce.yml` + `ce.sh` |
| bd (beads) | bd 1.3.4 (`7ef2fd05e`) | `examples/tracker/bd.yml` + `bd.sh` |
| task_manager | not installed | No example: not on `PATH` on the verification host, so neither `--help` nor an exchange could be checked |

Both wrappers need jq (verified with 1.8.2).

### Method

Each tool ran in a throwaway `git init` repository under `tmp/`, with a synthetic
git identity and no remote. CE listed that directory's `tasks/` with zero cards,
and `bd where` reported a database inside it, before the first write.

`dva validate` on the shipped files, with the binary from `make build`:

```text
$ DVA_FILE=examples/tracker/ce.yml ./bin/dva validate
{"config_file":"examples/tracker/ce.yml","errors":[],"suppressed":[],"valid":true,"warnings":[]}
exit=0
$ DVA_FILE=examples/tracker/bd.yml ./bin/dva validate
{"config_file":"examples/tracker/bd.yml","errors":[],"suppressed":[],"valid":true,"warnings":[]}
exit=0
```

The scratch copies validated too. `dva tracker check` on each copy passed with
`find_states: all`, `find_consistency: immediate` and the status operation
present; this is the only tracker operation DVA itself ran.

Sending (`--report`) was not implemented then, so the other operations were piped into
the wrappers by hand. Requests were built from a `dva tracker preview validate`
item of a synthetic configuration. `<fp>` below is its fingerprint,
`v1-72ef70d287d0979d43eaacfa`. Every response had `protocol: dva.tracker/v1`;
the table shows `items` or the error kind.

"Hostile" text means quotes, `$(...)`, backticks, Korean, CRLF, a verify
binding, a criteria heading, an unclosed HTML comment and code fence, and a
foreign fingerprint and `origin-key:` line.

### CE exchange

| Step | Result |
|---|---|
| find | `[]` |
| create, key `<fp>:0` | `ISSUE-001` open, `existing: false` |
| same create again | `ISSUE-001` open, `existing: true` |
| find, comment, status | `ISSUE-001` open |
| `ce task resolve ... fixed`, find | `ISSUE-001` closed |
| `ce task archive`, find | `ISSUE-001` closed |
| create, key `<fp>:0`, after archive | `ISSUE-001` closed, `existing: true` |
| create, key `<fp>:d48fcbb3dcd0`, hostile | `ISSUE-002` open, `existing: false` |
| find | `ISSUE-002` open, `ISSUE-001` closed |
| comment on `ISSUE-002`, hostile | `ISSUE-002` open |
| comment on archived `ISSUE-001` | error `invalid` |
| status of an unknown id | error `not_found` |
| find in a directory without `tasks/` | error `unavailable` |

After the run, `ce task validate --all` and `ce task gate` passed on the scratch
board. A separate probe board showed that a promoted issue card is reported as
open.

CE limits: `ce` has no comment command, so `ce.sh` appends a section to the card
file, and two comments at the same moment can lose one. There is no reopen. A
promoted issue stays open until the issue card is resolved or archived. The
request body is stored as a block quote with `<!--` and `| verify` altered,
because `ce task new` refuses them.

### bd exchange

| Step | Result |
|---|---|
| find | `[]` |
| create, key `<fp>:0`, hostile | new issue `A` open |
| find, comment (hostile), status | `A` open |
| `bd close`, find | `A` closed |
| reopen | `A` open |
| `bd close`, then create with the recurrence key | new issue `B` open |
| find | `B` open, `A` closed |
| status of an unknown id, a partial id, an id without the label | error `not_found` |

The stored title, description and comment kept the hostile text as data.
bd ignores the idempotency key, so two concurrent runs can create two issues.

### Not verified

- `find`, `create`, `comment`, `reopen` and `status` ran with the shell's full
  environment. Only `check` ran with the `PATH`, `HOME` and `LANG` that DVA passes.
- No end-to-end report through DVA, because sending was not implemented when these were recorded.
- `go test` was not run (blocked on this host by policy). This includes
  `TestExamplesValidateAgainstSchema`, which also loads the two new files.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Criterion 2 is covered. Open: `ce.sh` and `bd.sh` changed after the
   recorded exchanges, so both must be run again and recorded.
