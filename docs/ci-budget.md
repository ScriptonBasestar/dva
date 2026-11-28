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

- An unparseable or empty value fails before any command runs.
- A value already in the past is refused before anything starts; the message
  names `DVA_DEADLINE` and DVA exits non-zero. Read-only commands still work.
- When `DVA_DEADLINE` ends a step, the step is `timed_out`, the error names
  `DVA_DEADLINE` as the binding limit, and the receipt records the value in
  `external_deadline` (run: value, canonical UTC time, `binding`; step: value).
  `dva-resource-run/1` carries the same `external_deadline` object; this
  non-secret timestamp is the one environment value it records.
- `dva ci --dry-run` adds `budget_sources.deadline: DVA_DEADLINE` and an
  `external_deadline` preview (remaining time, `expired`, `binding` against the
  profile timeout). An expired value is shown, not refused, because a dry run
  starts nothing.
- Nested processes inherit exactly the caller's value. Configuration `env`
  cannot set or replace `DVA_DEADLINE`, and it is a reserved CI step `env` key.
  Interpolation of `${DVA_DEADLINE}` in commands is not sanitised.
- Bounded commands run in their own process group: at the deadline DVA sends
  TERM to the group, waits 750 ms, then sends KILL. Under `DVA_DEADLINE`, a
  command DVA would otherwise `exec` into runs as a supervised child instead,
  and DVA exits with its status. Detached background services (`dva up`
  process entries) and short internal probes are not bounded.
