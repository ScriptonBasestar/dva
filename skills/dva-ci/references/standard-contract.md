# Standard CI contract

This reference travels with the installed `dva-ci` skill. It summarizes the
portable contract implemented by DVA and is self-contained; users do not need
the engineering-definer repository. In a DVA source checkout, the fuller
implementation guide is `docs/ci-standard.md` and lifecycle details are in
`docs/ci-lifecycle.md`.

## Configuration shape

With `ci.contract: standard`, declare these four required entrypoints directly
under `ci`:

| Entrypoint | Purpose | Meaning |
| --- | --- | --- |
| `dev` | Fast feedback while editing | Runs quick development checks. |
| `commit` | Verify a commit candidate | Checks changes intended for the next commit. |
| `integrate` | Verify an integration candidate | Checks the candidate against its intended target. |
| `full` | Complete quality gate | Runs the full scope defined by the project. |

They are independent: none automatically includes another, and `full` does not
automatically run optional profiles. The project's declaration selects checks.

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
Products may use this DVA contract without adopting engineering-definer.

## Read-only discovery and evidence

- `dva ci --list --json` discovers required entrypoints, optional profiles and
  reusable checks without running them. Its `standard_definition.entrypoints`
  carries purpose, description and automatic inclusion metadata.
- `dva ci --help` explains the four standard entrypoints even when no project
  configuration is present.
- `dva manifest --json` keeps `ci_required_entrypoints` and adds `ci_entrypoints`
  metadata at manifest schema `1.15`.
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
