---
id: TASK-654
title: "tracker: command provider examples for CE, bd and task_manager"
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
- [x] The CE wrapper's find returns the archived first card as closed, its check declares find_states all and a find_consistency value, it maps "existing": true to the response item, and a recurrence after the first card is archived creates a second card | verify: human — the recorded scratch-board exchange in the card Outcome section
- [x] Every shipped example passes dva validate | verify: human — dva validate on each examples/tracker file, output recorded in the card
- [x] Each shipped example was exercised against the installed tool, with tool version and exchange recorded, and each omitted tool has a recorded reason | verify: human — read the card Outcome section

## Outcome

Recorded 2027-01-01. `ce.sh` and `bd.sh` changed after the first recording, so every
exchange below was run again on the files of commit `5dc636af`. The first recording is in
this file's history.

### Tools

| Tool | Version | Result |
|---|---|---|
| CE task board | ce 0.12.0 (commit `c23b05bd`) | `examples/tracker/ce.yml` + `ce.sh` |
| bd (beads) | bd 1.3.4 (`7ef2fd05e`) | `examples/tracker/bd.yml` + `bd.sh` |
| task_manager | prints no version | No example: its `task new` has no input for a card body |

Both wrappers need jq (verified with 1.8.2). DVA was the installed build of `e94954b5`.

The first recording called task_manager "not installed". It is installed, under a longer
name. Without a body input, a create would take two steps, and a failure between them would
leave a card that every later find matches but that has no report in it. `ce task new` takes
the body in the same call. Its `task new --origin-key` returned the same card with
`existing: true` on a replay. Its `task list --origin-key` printed an empty status both
before and after the card was resolved. How it treats an archived card was not observed.

### Method

Each tool ran in a throwaway `git init` repository outside this checkout, with a synthetic
git identity and no remote. CE listed that directory's `tasks/` with zero cards, and
`bd where` reported a database inside it, before the first write.

`dva validate` on the shipped files:

```text
$ DVA_FILE=examples/tracker/ce.yml dva validate
{"config_file":"examples/tracker/ce.yml","errors":[],"suppressed":[],"valid":true,"warnings":[]}
exit=0
$ DVA_FILE=examples/tracker/bd.yml dva validate
{"config_file":"examples/tracker/bd.yml","errors":[],"suppressed":[],"valid":true,"warnings":[]}
exit=0
```

`dva tracker check` on each copy passed with `find_states: all` and
`find_consistency: immediate`. Each copy then got one unknown top-level key, so that
`dva validate --report` had a problem to send. `<fp>` below is its fingerprint,
`v1-d8cd88528db3e8a39aaf4b26`.

Rows marked DVA went through the `dva` command. The others were piped into the wrapper by
hand with only `PATH`, `HOME` and `LANG` set, as DVA does. Every response had
`protocol: dva.tracker/v1`.

"Hostile" text means quotes, `$(...)`, backticks, Korean, CRLF, a verify
binding, a criteria heading, an unclosed HTML comment and code fence, and a
foreign fingerprint and `origin-key:` line. No command in it ran.

### CE exchange

| Step | Result |
|---|---|
| DVA `validate --report` | created `ISSUE-001` |
| find | `ISSUE-001` open |
| DVA `validate --report` again | commented on `ISSUE-001` |
| create, key `<fp>:0` again | `ISSUE-001` open, `existing: true` |
| comment (hostile), status | `ISSUE-001` open |
| DVA `tracker status --fingerprint` | `ISSUE-001` open |
| `ce task resolve ... fixed`, find | `ISSUE-001` closed |
| `ce task archive`, find | `ISSUE-001` closed |
| create, key `<fp>:0`, after archive | `ISSUE-001` closed, `existing: true` |
| comment on archived `ISSUE-001` | error `invalid` |
| DVA `validate --report`, after archive | created `ISSUE-002` |
| find | `ISSUE-002` open, `ISSUE-001` closed |
| create, new key, hostile | `ISSUE-003` open, `existing: false` |
| status of an unknown id | error `not_found` |
| find in a directory without `tasks/` | error `unavailable` |

After the run, `ce task validate --all` and `ce task gate` passed on the scratch board.

CE limits: `ce` has no comment command, so `ce.sh` appends a section to the card
file, and two comments at the same moment can lose one. There is no reopen. A
promoted issue stays open until the issue card is resolved or archived (seen in the first
recording, not repeated). The
request body is stored as a block quote with `<!--` and `| verify` altered,
because `ce task new` refuses them.

### bd exchange

| Step | Result |
|---|---|
| DVA `validate --report` | created issue `A` |
| find | `A` open |
| DVA `validate --report` again | commented on `A` |
| comment (hostile), status | `A` open |
| DVA `tracker status --fingerprint` | `A` open |
| `bd close`, find | `A` closed |
| reopen | `A` open |
| `bd close`, then DVA `validate --report` | created issue `B` |
| find | `B` open, `A` closed |
| create, hostile title and body | new issue `C` open |
| status of an unknown id, a partial id, an id without the label | error `not_found` |
| find in a directory without a database | error `unavailable` |

The stored title, description and comment kept the hostile text as data.
bd ignores the idempotency key, so two concurrent runs can create two issues.

### Not verified

- Two runs at the same moment, for either tool.
- `reopen` of the bd example through DVA; it was called by hand.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Criterion 3 is covered. Open: `ce.sh` and `bd.sh` changed after the
   recorded exchanges, so both must be run again and recorded.
2. 2027-01-01: Ran both changed wrappers again on scratch boards, this time also through
   `dva validate --report`, and replaced the Outcome section. Corrected the reason for having
   no task_manager example.
3. 2027-01-02: All criteria are met: both wrappers were run again on the shipped files, and the
   Outcome section records the exchanges and what was not verified. Full develop CI passed in
   GitHub Actions run 53155188061 (`423e7cad`).
