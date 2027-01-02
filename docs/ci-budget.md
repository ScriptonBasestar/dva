# CI budget inheritance

CI profiles may declare a semantic `kind` and the project may declare `ci.family`.
DVA reads the optional data-only `$XDG_CONFIG_HOME/dva/ci-budgets.yml`; when
XDG_CONFIG_HOME is absent, the OS user configuration directory is used.

```yaml
global:
  test: {timeout: 5m, warn_after: 3m}
families:
  cli:
    test: {timeout: 3m, warn_after: 2m}
```

Each field is selected in project, family, global, built-in order. An inherited
warning that would reach or exceed the effective timeout is reduced to 80% of
the timeout. A project warning is validated against the effective timeout.
The dry-run profile exposes `budget_sources`. `dva ci <profile> --plan --json` also reports `budget_kind`: `kind` is the kind the budget lookup uses and `source` is `project` for a declared `kind`, `name` when a standard profile name implies it (`audit` implies `full`), or empty when no kind applies. A family absent from the policy inherits global and built-in values. Policy is snapshotted once per configuration load. Known profile names receive built-in defaults when kind is omitted. The built-in kinds are dev, commit, push, unit, integration, test, e2e,
full, lint, compile, and build. A custom kind is supported when policy or the project supplies both budget fields. Uncategorized custom profiles retain the existing requirement for an explicit timeout. Commit retains its established hard maximum.

## Event budgets

Use `dva ci --budget push --json` to read the event, resolved profile, timeout,
warning and admission wait in milliseconds (`timeout_ms`, `warn_after_ms`,
`wait_timeout_ms`) without running checks. The wait is separate from execution.
Use `quick`, `static`, `affected` or `full` to query a declared verification profile.
The compatibility keys `dev`, `commit`, `push`, `merge`, `integrate` and `release`
remain available. `budget_scope` is `profile` for executable plans and `publication`
for the `merge` time limit. Executable profiles must exist after resolving the push alias.
The [GitHub PR workflow](ci-workflow.md) does not invoke `dva ci push`.

For every local branch and worktree, `dva ci push` uses the dev plan, execution
and queue identity unless the project declares a separate profile as below.
An invalid declaration fails. The four required standard profiles stay unchanged.

```yaml
ci:
  profiles:
    push:
      timeout: 20s
      steps: [{name: lint, run: make lint}]
```

Built-in warning and execution limits are 30s and 1m for dev and explicit push,
10s and 30s for commit. The merge event only budgets publication. It reads
`global.merge` from the user policy, defaults to 10s and 30s, and caps the
deadline at 30s. Queue heavy integrate checks against the published commit
and its previous base after publication.

## External deadline

A caller that owns a per-task budget (for example an agent runtime) exports
`DVA_DEADLINE` as an absolute RFC 3339 time, such as `2026-11-28T09:30:00Z`.
DVA keeps owning termination: every CI step, `dva resource run` command,
lifecycle subprocess and in-process lifecycle wait of `dva up`, `dva stop` and
`dva restart` (composition readiness, tunnel readiness, `--wait`) runs under
min(its own budget, `DVA_DEADLINE`). The value
only shortens a budget; a later deadline never lengthens a DVA timeout, and on a
tie the DVA limit stays the reported cause.

A caller that cannot fix an absolute time in advance, such as a hook that runs
before a permission prompt whose wait must not count, exports the relative
`DVA_TIME_BUDGET_SECONDS` (a positive whole number of seconds) instead. The
outermost DVA converts it once, at its own start, into now + N, keeps the
earlier of that and any `DVA_DEADLINE` (a tie keeps the absolute value),
exports the result as `DVA_DEADLINE` and removes `DVA_TIME_BUDGET_SECONDS` from
every child environment, so nested DVA processes never restart the clock.

- An unparseable or empty value of either variable fails before any command
  runs.
- A deadline already in the past is refused before anything starts; the
  message names `DVA_DEADLINE`. Only paths that start work check it (CI runs,
  `dva resource run`, lifecycle subprocesses and `exec` hand-offs, `dva up`
  process starts), so read-only commands such as `dva ci --lookup`, `dva
  status`, resource status and recovery, compare status and `dva target <id>
  status` still work. `dva up`, `dva stop` and `dva restart` with `--dry-run`
  start nothing and do not apply the deadline, so the preview still prints;
  without `--dry-run` an expired value ends them with exit code 124 before
  anything starts. With neither variable set, DVA behaves exactly as without
  this feature.
- When the deadline ends a step, the step is `timed_out`, the error names the
  binding input (`DVA_DEADLINE <time>`, or `DVA_TIME_BUDGET_SECONDS=<n> budget
  (DVA_DEADLINE <time>)`), and the receipt records it in `external_deadline`
  (run: value, canonical UTC time, `source`, `budget_seconds`, `binding`; step:
  value). `dva-resource-run/1` carries the same `external_deadline` object;
  these non-secret values are the only environment values it records. A
  nested DVA sees only the converted absolute value and reports
  `source: DVA_DEADLINE`.
- Exit status: an expired-deadline refusal or work the external deadline ended
  (including a lifecycle wait) exits 124, the `timeout(1)` convention `dva
  resource run` already used. `dva
  ci` has no distinct timeout status, so a profile or step timeout that
  `DVA_DEADLINE` did not cause still exits 1.
- `dva ci --dry-run` sets `budget_sources.deadline` to the source
  (`DVA_DEADLINE` or `DVA_TIME_BUDGET_SECONDS`) and adds an `external_deadline`
  preview (remaining time, `expired`, `binding` against the profile timeout). An
  expired value is shown as `expired: true`, not refused, because a dry run
  starts nothing.
- Nested processes inherit exactly the resolved value. Configuration `env`
  cannot set or replace either variable, and both are reserved CI step `env`
  keys. Interpolation of `${DVA_DEADLINE}` in commands is not sanitised: a
  configuration variable of that name can change the interpolated text, never
  the enforced deadline.
- Bounded commands run in their own process group: at the deadline DVA sends
  TERM to the group, waits 750 ms, then sends KILL. When a bounded command exits
  normally, DVA still sweeps its group, so background descendants it left
  behind are terminated; a bounded run leaks no processes. A descendant that
  still holds the captured output after a successful command does not turn the
  success into a failure; it is swept with the group.
- DVA forwards INT, TERM and HUP to the bounded group. It cannot forward
  SIGKILL: if DVA itself is killed with SIGKILL, the bounded command, which is
  outside DVA's process group, keeps running until it ends on its own. macOS has
  no parent-death signal (Linux `Pdeathsig`) to tie it to DVA.
- Interactive commands are not deadline-supervised. When the command's stdin
  is DVA's controlling terminal, DVA refuses an expired deadline and otherwise
  runs (or `exec`s into) the command as before, in the terminal's foreground
  group: a separate group would stop on a terminal read with SIGTTIN and lose
  Ctrl-C, Ctrl-Z and window-size signals. DVA then prints one stderr line,
  `dva: DVA_DEADLINE not enforced: interactive terminal command`, so the run is
  never mistaken for a bounded one. The agent hook that sets `DVA_DEADLINE`
  never targets interactive commands.
- Under a deadline, a non-interactive command DVA would otherwise `exec` into
  runs as a supervised child instead, and DVA exits with its status (128 +
  signal number for a signalled child). Detached background services (`dva up`
  process entries) refuse an expired deadline before starting but are not
  bounded once started; short internal probes are not bounded.
