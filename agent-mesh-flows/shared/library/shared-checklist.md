# DVA Configuration Self-Review Checklist (Shared)

> Single source of truth for dva.yml validation checklist.
> Referenced by: improve prompt (auto mode), guided improve pipeline gates (interactive mode).

## Mandatory Checks (before finalizing dva.yml)

### Version & Header
- [ ] `version` is optional or set to the reader floor — never the running CLI version; subprojects are checked independently, not against root
- [ ] `yaml-language-server: $schema=...` comment on first line

### Structure
- [ ] Section order follows canonical: version → vars → environment → env_file → stack → plans → environments → sites → health_checks → interaction → provision → modules → subprojects → endpoints → infra → ssh → devcontainer
- [ ] `env_file:` uses object format (`files:` array; optional top-level `required:`)
- [ ] sops evidence present (`.sops.yaml`, `*.enc`, `*.sops.*`) → the matching `env_file` entry declares `sops_source:`
- [ ] `stack:` section present (no legacy `compose:` root-level)
- [ ] New/rewrite config has at least one named `plans:` entry
- [ ] Custom `checks:` do not duplicate built-in doctor checks
- [ ] `provision:` exists only when setup/initialization work is required

### Stack & Compose
- [ ] `stack.{entry}.runners.compose.tags: [infra]` present on primary compose runner
- [ ] All files in `stack.{entry}.runners.compose.files` actually exist
- [ ] Discovery included `ops/*/compose.y*ml`, not only root compose files
- [ ] App-dependent DB/middleware are on an infra plan separate from native app plans
- [ ] Multi-stack entries do not redundantly list same base compose file
- [ ] All services have `tags:`
- [ ] Compose file has top-level `name:` matching `stack.{entry}.runners.compose.project_name`

### Ports & Endpoints
- [ ] All host ports are project-unique (no common defaults: 5432, 6379, 3000, 8080, etc.)
- [ ] User-facing ports declared in `endpoints:` section (not `services.ports`)

### Health Checks
- [ ] All `health_checks` have `start:` and/or `start_hint:` (not both with identical values)
- [ ] Health check URLs use the same port as the runner (literal, or the same `${VAR:-DEFAULT}` the runner reads)

### Lifecycle ownership
- [ ] Each Compose service has one lifecycle owner: compose stack + plan
- [ ] No matching `applications.*.run.docker.service` for a Compose-owned service
- [ ] No standalone docker runner generated for an existing Compose service
- [ ] Native app processes use native/process runners selected by plans
- [ ] `plans.entries[].depends_on` has no circular references

### Interaction Commands
- [ ] Host build commands use `runner: local`
- [ ] Reserved commands use `replace:` hooks
- [ ] No reserved DVA command names as plain interaction keys
- [ ] No echo wrapper commands
- [ ] DVA-owned actions do not use `command: make …` or raw `docker compose up` as the implementation

### Provision
- [ ] No `run: "dva <command>"` calls in provision steps
- [ ] No raw compose/docker lifecycle command duplicates a named plan
- [ ] No synthetic default/full/reset profile without setup evidence

### Subprojects (if applicable)
- [ ] Subprojects use `exclude_tags: [infra]`
- [ ] No `description:` field in subprojects (only `path`, `exclude_tags`, `import`)
- [ ] Every declared subproject has its own `dva.yml`; never a path-only placeholder
- [ ] Present `.gz-git.yaml` children with a dev/app surface are declared under `subprojects`
- [ ] Nested same-repo `dva.yml` (for example `prototype/`) is a subproject, not a cwd-only config

### Plans & runner strategy
- [ ] Plans select only declared runners
- [ ] Compose service subsets use `plans.entries[].services`
- [ ] Compose profile selection uses `plans.entries[].profiles`; legacy `modes.*.compose_profiles` is migration-only
- [ ] Each plan explicitly contains the full capability closure; it does not assume another plan is an overlay
- [ ] `local-infra` contains only verified core providers; `local-dev` adds verified native apps; `full-stack`, `observability`, and `tools` are opt-in
- [ ] Every required capability has exactly one lifecycle provider
- [ ] Injected `capability_bindings` have provider/consumer evidence, are materialized through supported DVA fields, and are not emitted as new config keys
- [ ] `default_plan` is safe, local, and non-destructive; it is never generated as `full-stack`
- [ ] Environments distinguish dev/stg/prd variables
- [ ] Sites distinguish local/remote host differences

### Final Validation
- [ ] `dva config validate` exits with ERROR 0

### CI Initial Setup
- [ ] Read the declared profiles and their callers. Map each check to its event and input scope before choosing a name. Preserve existing required checks and callers when splitting a profile.
- [ ] Use the [CI naming and event contract](https://github.com/ScriptonBasestar/dva/blob/master/docs/ci-lifecycle.md#재사용할-검사-묶음) when proposing new profiles. Keep E2E outside `test`, include project-required E2E in `full`, and keep any `audit` scope identical to `full --fresh`.
- [ ] Check the merged declarations and compare profile names, step scopes and budgets with the actual callers. Use the manifest, or `dva ci <profile> --plan --json` on versions that support it.
- [ ] Inspect logical CPU and available memory, distinguish measurements from estimates, and record unknown memory with conservative initial `tool_jobs: 1`
- [ ] Inspect CI step dependencies, existing worker settings, and command-level parallel flags
- [ ] Start with one heavy stage and build workers capped by logical CPU count and four; use at most two below 8 GiB available memory and one below 4 GiB
- [ ] Keep machine-specific `tool_jobs` in local `dva.override.yml` and preserve existing user settings without automatic overwrite
- [ ] Keep `RUST_TEST_THREADS: 1` unless DB, ports, files, global state, and rate-limit sharing are proven isolated, then set step-level threads within the selected worker budget; preserve required test coverage when splitting collision suites
- [ ] Record shared isolation conditions in shared config and existing docs and compare serial and selected values with separate cold and warm timings and failure counts
