# Standard CI contract

This reference travels with the installed `dva-ci` skill. It summarizes the
portable contract implemented by DVA. In a DVA source checkout, the fuller
implementation guide is `docs/ci-standard.md` and lifecycle details are in
`docs/ci-lifecycle.md`.

## Configuration shape

With `ci.contract: standard`, declare these four required entrypoints directly
under `ci`: `dev`, `commit`, `integrate`, and `full`. They are independent; DVA
does not infer that one includes another. A `full` entrypoint only covers the
checks its declaration selects.

Register reusable command bodies by name in `ci.checks`. Entrypoint and profile
steps can select them with `uses`. Keep optional named groups under
`ci.profiles`. Add product-specific check names and profiles as needed; do not
invent extra root-level entrypoint keys.

```yaml
ci:
  contract: standard
  checks:
    lint: {run: make lint}
    unit: {run: make test-unit}
  dev:
    steps: [{uses: lint}]
  commit:
    steps: [{uses: lint}, {uses: unit}]
  integrate:
    steps: [{uses: lint}, {uses: unit}]
  full:
    steps: [{uses: lint}, {uses: unit}]
  profiles:
    smoke:
      steps: [{name: smoke, run: make smoke}]
```

The example is structural only. Each product owns its real commands, scope,
prerequisites, environment and acceptance evidence. Add product-specific named
checks and profiles as needed; keep the four root entrypoint names fixed.

## Read-only discovery and evidence

- `dva ci --list --json` discovers required entrypoints, optional profiles and
  reusable checks without running them.
- `dva ci <name> --plan --json` shows the resolved scope and `contract_revision`.
- `dva ci <profile> --lookup` inspects step reuse eligibility without running
  checks. Review `covered` and every step state; a successful lookup is not a
  passing gate. Checkout isolation remains the default for reuse.
- `dva ci show <run-id> --json` includes `contract`, `contract_revision`,
  `entrypoint`, `scope` and `satisfied` when the receipt carries standard
  evidence. Legacy receipts omit these fields.

Treat `satisfied: false` as explicit failure evidence. A missing field is
unknown, not `false` or `true`. A plan does not prove a check ran. Confirm the
requested entrypoint and input match, successful execution, full scope, and
`satisfied: true` before accepting a standard gate.

A host static-only provider returns narrow check evidence and may explicitly
leave a full gate required. Do not count its result as a standard `commit` or
`full` pass.
