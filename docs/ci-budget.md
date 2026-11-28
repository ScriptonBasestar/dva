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
The dry-run profile exposes `budget_sources`. A family absent from the policy inherits global and built-in values. Policy is snapshotted once per configuration load. Known profile names receive built-in defaults when kind is omitted. The built-in kinds are dev, unit, integration, test, e2e,
full, lint, compile, and build. A custom kind is supported when policy or the project supplies both budget fields. Uncategorized custom profiles retain the existing requirement for an explicit timeout. Commit retains its established hard maximum.

## External deadline

A caller that owns a per-task budget (for example an agent runtime) exports
`DVA_DEADLINE` as an absolute RFC 3339 time, such as `2026-11-28T09:30:00Z`.
DVA keeps owning termination: every CI step, `dva resource run` command and
lifecycle subprocess runs under min(its own budget, `DVA_DEADLINE`). The value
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
  message names `DVA_DEADLINE`. Read-only commands still work.
- When the deadline ends a step, the step is `timed_out`, the error names the
  binding input (`DVA_DEADLINE <time>`, or `DVA_TIME_BUDGET_SECONDS=<n> budget
  (DVA_DEADLINE <time>)`), and the receipt records it in `external_deadline`
  (run: value, canonical UTC time, `source`, `budget_seconds`, `binding`; step:
  value). `dva-resource-run/1` carries the same `external_deadline` object;
  these non-secret values are the only environment values it records. A
  nested DVA sees only the converted absolute value and reports
  `source: DVA_DEADLINE`.
- Exit status: an expired-deadline refusal or work the external deadline ended
  exits 124, the `timeout(1)` convention `dva resource run` already used. `dva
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
  behind are terminated; a bounded run leaks no processes.
- Supervision under a deadline is for non-interactive runs. The command leads
  its own process group, which is not the terminal's foreground group, so a
  command that reads the terminal can stop with SIGTTIN.
- Under a deadline, a command DVA would otherwise `exec` into runs as a
  supervised child instead, and DVA exits with its status. Detached background
  services (`dva up` process entries) and short internal probes are not
  bounded.
