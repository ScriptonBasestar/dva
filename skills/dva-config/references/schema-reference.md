# DVA Configuration Schema Reference

> Canonical schema: `internal/config/schema.json` — always validate against it.

## Critical Rules (MUST follow)

1. **`plans:` are the current execution model** — Use named plans for new or
   rewritten configs. `modes:` is a migration-only legacy section. `applications:`
   is not legacy but removed: it fails validation, and `dva config migrate`
   converts it to stack entries with `native` runners.
2. **`compose.yml` should have `name:`** — Top-level `name: {project}` in compose.yml is a recommended convention that `dva config validate` does not enforce. Without it, `docker compose up` uses the directory name as project, causing port conflicts with DVA's `project_name`.
3. **`version:` field** — Optional. Keep the compatibility floor `dva init` writes unless the config needs a newer feature. It declares the **minimum** DVA version the config requires of its reader — not the version of the binary that generated it. Omit it for no compatibility gate. Pinning it to the running CLI version makes every generated config refuse to load on an older DVA. Subproject `version:` is checked against the running DVA independently; it is never compared to root. Canonical source: `internal/config/version.go`.
4. **`health_checks`: `start` and `start_hint` are both optional** — `start` enables DVA auto-start (background process with PID tracking). `start_hint` is human-readable text shown by `dva status` when the service is not ready. If `start` is set, `start_hint` is optional (only needed when the hint text should differ from the start command, e.g., friendlier instructions). If only `start_hint` is set, no auto-start occurs — DVA just displays the hint. Setting both to identical values is redundant and triggers a validation warning.
5. **Port conventions** — Never use common default ports as host ports: 2181, 3000, 3306, 5432, 6379, 8080, 8443, 9090, 9092, 9200, 15672, 27017. Pick a project-specific range instead (e.g. 11100-11199).
6. **`stack:` NOT top-level `compose:`** — Infrastructure compose MUST be declared under `stack.<entry>.runners.compose`.
7. **`runner: local` for host commands** — Interaction commands that run on the host (not inside containers) MUST use `runner: local`. Never wrap host commands in `echo 'Run: ...'`.
8. **Complete reserved command list** — These 26 DVA command names are ALL reserved and MUST NOT appear as plain interaction commands: `up`, `down`, `stop`, `restart`, `build`, `logs`, `status`, `show`, `ls`, `run`, `config`, `doctor`, `provision`, `version`, `console`, `help`, `compose`, `validate`, `manifest`, `kubectl`, `ktl`, `ssh`, `skill`, `completion`, `init`, `agent-deny`. If the project needs a similar function, either use `replace:` hooks (for hookable ones: build/down/logs/restart/stop/up) or rename (e.g., `service-status` instead of `status`, `app-show` instead of `show`). `stack`, `app`, `infra`, and `clean` left this list with the commands themselves (docs/43) and are now ordinary interaction keys. Canonical source: `internal/config/reserved.go`.
9. **Health check URLs: match the port the runner uses** — Health check `url:` and `address:` fields are expanded against the entry's vars (plan vars, then OS environment) each time they are probed. Use a literal port (e.g., `http://localhost:14000/health`) when the runner's port is literal; when the runner reads a port var, use the same var and default (`http://localhost:${WEB_PORT:-14000}/health`) so a compare variant with its own `WEB_PORT` is probed on that port.
10. **`stack.<entry>.runners.compose.tags: [infra]`** — The compose-level `tags:` field is an optional convention that `dva config validate` does not enforce, and `dva init` omits it. Add it when plans filter by tag. It sets default tags for all services under that entry. Typically `tags: [infra]` for the main infrastructure compose.
11. **Stack compose.files: verify existence** — Every file listed in `stack.{entry}.runners.compose.files` MUST actually exist in the TARGET project. Do NOT assume overlay files exist.
12. **Multi-stack entries: no duplicate base files** — When creating separate stack entries for overlays, each entry should list ONLY its own overlay file(s). Do NOT repeat the base `compose.yml` in every entry. Exception: if an overlay file uses `extends` or `depends_on` referencing base services, include the base but document why.
13. **`services:` is tags-only** — The `services` map under `stack.{entry}.runners.compose` exists ONLY for tag-based filtering. Port information is read from compose.yml at runtime.
14. **`endpoints:` for access metadata** — Use the top-level `endpoints:` section to declare user-facing URLs, labels, tags, and sub-paths. For compose services, use `source: "{service}:{host_port}"` to reference compose ports. For non-compose services, specify `url:` directly.
15. **One stack entry + plans, not multi-stack split** — Do NOT create separate stack entries (e.g., `compose` + `compose-full`) to model different operational configurations. Use ONE stack entry with ALL compose files and control service selection via `plans.*.entries[].services`. Exception: genuinely different infrastructure backends (e.g., compose for local + kubectl for staging).
16. **Single lifecycle owner** — A Compose service is started only by its
    compose stack entry through a plan. Do not also generate a standalone docker
    runner, a raw `docker compose up` interaction, or a provision start step for
    that service. A `docker` runner means standalone `docker run`, not Docker
    Compose. (Removing `applications:` removed the second lifecycle owner this
    rule was mostly written against; the remaining three shapes still collide.)

## dva.yml Structure

**Canonical section order** (omit unused sections, but keep this order):
`version → vars → environment → env_file → stack → plans → default_plan → environments → sites → checks → suggestion_ignore → health_checks → interaction → provision → modules → subprojects → endpoints → infra → ssh → devcontainer`

`modes` and `default_mode` were removed in v0.5.0. Read them only as raw migration inputs; current configurations use plans and stack runners.

`applications:` was removed. Declare each app as a stack entry with a `native` runner (see
`stack.api` below) and run `dva config migrate` to convert an existing file. A config that
still carries the key is rejected by `dva config validate`, not merely warned about.

```yaml
version: "{CURRENT_DVA_VERSION}"   # Use the version from the prompt's CRITICAL section

vars:                           # Template variables for interpolation (optional)
  PROJECT_NAME: myapp
  PORT_BASE: "11100"

environment:                    # Global environment variables
  VAR_NAME: value

env_file:                       # .env file loading (optional)
  files:
    - path: .env.example
      required: true
    - path: .env
      required: false
      sops_source: .env.enc     # optional: sops-encrypted file that produces this plaintext
  required: false               # optional: mark all listed files required

# --- Infrastructure Orchestration Declarations ---
# Each entry declares one or more named runners. Plans choose what actually runs.
stack:
  infra:                          # Logical compose bundle
    default_runner: compose
    runners:
      compose:
        files:
          - compose.yml           # Primary compose file
          # - compose.tools.yml   # Optional dev tools overlay
        project_name: myapp       # MUST match compose.yml top-level `name:`
        up_options: ["-d", "--wait"]
        tags: [infra]             # Default tags for all services
        services:                 # Per-service TAG metadata only
          {service-name}:
            tags: [infra, data]   # Used for tag-based filtering

  # --- Long-running app processes (API servers, workers, etc.) ---
  # An app is a stack entry like any other; `native` is the runner that starts a host
  # process. This is the shape `dva config migrate` writes when converting `applications:`.
  api:                            # Short name: api, worker, web, scheduler
    description: "{human-readable description}"
    tags: [app]                   # For filtering
    default_runner: native
    runners:
      native:
        dir: "relative/path"      # Working directory (default: config dir)
        build: "cargo build -p api"   # Run by `dva build <plan>`
        run: "cargo run --release -p api"
        env:                      # Entry-scoped env vars; plan vars override these
          PORT: "11200"
    health_checks:                # Readiness, keyed by the entry it belongs to
      api:
        type: http
        url: "http://localhost:11200/health"
        timeout: 5
        ready_timeout: 120
    # Operational variants (hot-reload, debug) are their own entries selected by a plan —
    # entries declare one command, so there is no second `dev:` command inside one entry.

  # --- Multi-stack: only for different backends ---
  # Use ONE stack entry + plans for operational variants (NOT separate entries).
  # Only separate stack entries for genuinely different infrastructure:
  # infra:
  #   default_runner: compose
  #   runners:
  #     compose:
  #       files: [compose.yml]
  # k8s:                          # Staging Kubernetes
  #   plugin: kubectl
  #   namespace: myapp-dev

interaction:
  # --- Container commands (service-based) ---
  {name}:
    description: "{human-readable description}"
    service: {compose-service-name}   # Runs inside this compose service
    command: {shell command to execute}
    tags: [build]                     # Optional tags for filtering
    subcommands:                      # Optional nested commands
      {sub-name}:
        description: "{description}"
        service: {service}
        command: {sub command}

  # --- Host commands (runner: local) ---
  # Use `runner: local` when the command runs on the HOST, not inside a container.
  # Typical for: build, test, lint, fmt, check — commands using local toolchains.
  {name}:
    description: "{human-readable description}"
    command: {shell command}
    runner: local                     # Executes on host, not in container
    tags: [build]

  # --- Namespace-only parent (subcommands only, no direct command) ---
  db:
    description: "Database management"
    subcommands:                      # Parent has no command — acts as namespace
      shell:
        service: postgres             # Container command
        command: psql -U dev -d mydb
      migrate:
        command: "make db-migrate"    # Host command
        runner: local

  # --- Reserved command hooks ---
  # ALL reserved DVA commands (MUST NOT use as plain interaction keys):
  #   up, down, stop, restart, build, logs, status, show, ls, run,
  #   config, doctor, provision, version, console,
  #   help, compose, validate, manifest, kubectl, ktl, ssh, skill, completion, init, agent-deny
  # (26 names. `stack`, `app`, `infra`, and `clean` were removed in docs/43 and are now
  #  ordinary interaction keys — `dva down <plan> --purge` replaces `clean`.)
  # Hookable subset (supports before/replace/after): build, down, logs, restart, stop, up
  # Non-hookable (rename if needed): status→service-status, show→app-show, ls→app-ls
  # `replace:` and `subcommands:` can coexist — subcommands remain accessible.
  # NEVER use `run: "dva <command>"` in replace: hooks — use direct commands instead.
  build:
    replace:                          # Replaces DVA's built-in build
      - step: "Build application"
        run: "make build"
    subcommands:                      # Accessible as `dva build api`, `dva build docker`
      api:
        command: "make build-api"
        runner: local

provision:                      # Setup automation
  {profile-name}:
    - command 1                 # String form (shorthand)
    - step: Step name           # Step form (recommended)
      run: command
    - step: Multi-command step
      run:
        - command 1
        - command 2
    - step: "Information"       # Display-only step (no run:)
      note: "Run 'dva up' to start development"
    # AVOID: `run: "dva <command>"` in provision — creates bootstrap circular dependency
    # Use direct commands instead: `run: "cargo build"` not `run: "dva build"`

modules:                        # Module imports (.sb/dva/*.yml)
  - module-name

environments:                   # Environment configs (--env/-E flag)
  {env-name}:
    description: "{human-readable description}"
    environment:                  # Env var overrides
      VAR: value
    stack: [entry1]               # Stack entries to include for this environment

plans:                          # Named deployment plans (optional)
  {plan-name}:
    description: "{human-readable description}"
    environment: dev             # Environment to activate
    site: local                  # Site to activate
    vars:                        # Plan-specific variables
      KEY: value
    entries:                     # Ordered stack entries for this plan
      - name: infra
        runner: compose
        order: 10
        depends_on: []
        services: [postgres, redis]
        profiles: [tools]        # Compose profiles to activate for this entry

sites:                          # Host-based execution conditions (optional)
  {site-name}:
    description: "{human-readable description}"
    vars:
      KEY: value
    entry_overrides:             # Site-specific stack entry overrides
      {entry-name}:
        runner: local
        vars:
          KEY: value

health_checks:                  # Non-compose service health checks
  {name}:
    type: http|tcp|command
    url: http://localhost:PORT   # for http type
    address: localhost:PORT      # for tcp type
    command: "check command"     # for command type
    start: "start command"       # Auto-start command (background, PID tracked)
    start_hint: "manual start instructions"  # Shown when start is not set
    timeout: 5                   # Health check timeout in seconds (default: 2)
    ready_timeout: 120           # Max wait after auto-start in seconds (default: 30)

checks:                         # Environment checks for `dva doctor`
  - name: "Check description"
    type: docker_socket|file_exists|command
    path: "file/path"           # for file_exists
    command: "shell command"    # for command type
    timeout: "30s"              # optional positive Go duration; command only, default 10s
    fix_hint: "How to fix"

subprojects:                    # Subproject references
  {name}:
    path: relative/path
    exclude_tags: [infra]       # Tags the parent drops on `p:k`, `run --project`
                                # and `ls --project`. A `p/k` import is NOT filtered.
    import:                     # Optional; non-empty imports require child dva.yml
      plans: [local-dev]
      interactions: [shell]
      provision: [setup]

endpoints:                      # User-facing access URLs
  # For compose services: use source to reference compose service:port
  {endpoint-name}:
    source: "{service}:{host_port}"  # Auto-resolves URL from compose port
    label: "Human-readable label"
    tags: [app]                      # Inherited from services if omitted
    paths:                           # Optional sub-paths
      /health: "Health endpoint"
      /api/v1: "REST API"
  # For non-compose services: specify url directly
  {endpoint-name}:
    url: "http://localhost:8080"     # Manual URL (local process, external)
    label: "Local Dev Server"
    tags: [app, local]

infra:                          # Remote infrastructure references (optional)
  {infra-name}:
    git: "https://github.com/org/repo"  # Git repository URL
    ref: main                          # Branch or tag
    path: "k8s/overlays/dev"           # Path within repo

ssh:                            # SSH configuration (optional)
  agent_image: "ghcr.io/org/ssh-agent:latest"
```

### Endpoints vs Services — When to Use What

| Information | Where it belongs | Example |
|-------------|-----------------|---------|
| Service tags (filtering) | `stack.<entry>.runners.compose` -> `services` | `postgres: { tags: [infra, data] }` |
| Port labels, URLs | `endpoints` | `db: { source: "postgres:15432", label: "PostgreSQL" }` |
| Sub-paths | `endpoints` | `paths: { /health: "Health check" }` |
| HTTP flag | `endpoints` | Inferred from source port or explicit in url |

**Anti-pattern:** Do NOT create `compose` + `compose-full` as separate stack entries — this duplicates service definitions and compose file references.

## compose.yml Requirements

When generating or modifying `compose.yml`, ensure:

```yaml
# REQUIRED: top-level name must match dva.yml stack.<entry>.runners.compose.project_name
name: myapp

services:
  # ... service definitions ...
```

- **`name:` is mandatory** — prevents directory-name-based project naming conflicts
- Use `compose.yml` (not `docker-compose.yml`) — DVA convention
- No `version:` key — Compose Specification doesn't require it
- All core services should have `healthcheck:` defined
- Use profile-gated services for optional app services: `profiles: ["rust"]`

## Modes & Environments — CLI Flag Reference

### Plan entry profiles (current route)

Select Compose profiles on the plan entry that owns the Compose runner. This is the
current route for named plans and passes each value as a `--profile` flag to Docker
Compose. Service selection and profile selection are independent and can be combined.

```yaml
plans:
  local-dev:
    entries:
      - name: infra
        runner: compose
        services: [db, redis]
        profiles: [tools]
```

### --mode/-M (Modes, legacy)
Removed in v0.5.0. Use config migrate for raw legacy input and run named plans.

**Single stack + plans pattern (preferred):** Use ONE stack entry with all compose files and control service selection via `plans.*.entries[].services`:
```yaml
stack:
  infra:
    default_runner: compose
    runners:
      compose:
        files: [compose.yml, compose.dev-full.yml]  # All overlays in one entry
        services:
          db:    { tags: [infra] }
          redis: { tags: [infra] }
          app:   { tags: [app] }
plans:
  local-infra:
    entries:
      - name: infra
        runner: compose
        services: [db, redis]
```

**Anti-pattern:** Do NOT create `compose` + `compose-full` as separate stack entries — this duplicates service definitions and compose file references.

**`suggestion_ignore` (optional):** Legacy strings or object rules for uncovered Makefile/package.json suggestions. Objects require a nonblank `pattern` and `reason`; glob objects also require positive `max_matches`. Counts cover actual hidden candidates under the first matching rule; exceeding the cap fails `--strict`. Reasons remain visible in `--show-ignored` and JSON.
```yaml
suggestion_ignore:
  - "*-release"     # CI-only release builds
  - "clippy*"       # covered by lint interaction
  - "test-e2e-*"    # covered by e2e interaction
  - pattern: "benchmark-*"
    reason: "CI-only benchmarks"
    max_matches: 2
```

Interaction metadata can declare `intentional_shadow: true` only to acknowledge a local root literal `child:command` key shadowing a declared subproject route; stale declarations warn and reserved keys remain errors. `suggestion_aliases: {makefile: [target]}` links a runnable local interaction to a documented root Makefile target for suggestion coverage. It creates no runtime alias, cannot claim coverage through an imported child, and duplicate target ownership fails validation. Preserve these fields when rewriting config; see [validation reference](https://github.com/ScriptonBasestar/dva/blob/master/USAGE.md#config-validate).

Compose profile selection belongs to plans.<name>.entries[].profiles.

### --env/-E (Environments)
Selects a named environment from `environments:` section. Determines WHAT settings to use.

```bash
dva up --env dev         # Development settings
dva up -E stg            # Staging settings
dva up -M native -E stg  # Combined: native mode + staging env
```

**Environment resolution logic:**
1. Lookup name in `environments:` map
2. Merge `environment:` vars into compose context
3. Named plans select their environment through plans.<name>.environment. --mode/-M was removed.

## Health Checks — Start & Hint Patterns

### Pattern 1: Auto-start only (most common)

A native stack entry owns startup; entry health checks own readiness. Top-level
health_checks.start/start_hint have no mode executor in v0.5.0.

```yaml
stack:
  api:
    default_runner: native
    runners:
      native:
        command: uv run uvicorn app:app --port 8000
    health_checks:
      ready:
        type: http
        url: http://localhost:8000/health
plans:
  local-dev:
    entries:
      - name: api
```

### Pattern 2: Auto-start with different hint text

Keep startup in the native runner command. A health-check hint is diagnostic
metadata, never a second process owner.

### Pattern 3: Hint only (no auto-start)

For an external service, declare its readiness check on the owning stack entry
or use a non-mutating doctor check. Do not add a top-level start command.

### Rules

- Stop existing mode-owned processes with 0.4.x before upgrading.
- Migration previews with remaining modes fail and preserve the source.
- Named plans keep the process and readiness declaration under one lifecycle owner.

## Interaction Patterns by Project Type

### Runner Selection Rule

Commands fall into two categories:

| Category | `runner` | `service` | When to use |
|----------|----------|-----------|-------------|
| **Container command** | (omit) | required | Runs INSIDE a compose service (db console, redis-cli) |
| **Host command** | `local` | (omit) | Runs on HOST machine (cargo build, go test, npm test) |

**Anti-pattern:** Never use `echo 'Run: ...'` as a command. If the command runs on the host, use `runner: local`.

### Hybrid Pattern (devbox with native app development)

When infra runs in Docker but the app is built/tested natively on the host:

```yaml
interaction:
  # Container commands — run inside compose services
  db:
    description: "PostgreSQL console"
    service: postgres
    command: psql -U ${POSTGRES_USER:-dev} -d ${POSTGRES_DB:-devdb}
  redis:
    description: "Redis CLI"
    service: redis
    command: redis-cli

  # Host commands — run on the developer's machine
  build:
    replace:
      - step: "Build application"
        run: "make build"
  test:
    description: "Run all tests"
    command: "cargo test"
    runner: local
    tags: [test]
  lint:
    description: "Run linter"
    command: "cargo clippy -- -D warnings"
    runner: local
    tags: [quality]
```

### Go (host build)
```yaml
interaction:
  test:
    description: "Run tests"
    command: "go test ./..."
    runner: local
  build:
    replace:
      - step: "Build binary"
        run: "make build"
  lint:
    description: "Run linters"
    command: "golangci-lint run"
    runner: local
```

### Go (container build)
```yaml
interaction:
  shell:
    description: "Open shell in app container"
    service: app
    command: /bin/bash
  test:
    description: "Run tests"
    service: app
    command: go test ./...
  build:
    description: "Build binary"
    service: app
    command: make build
```

### Rust (host build — typical for devbox pattern)
```yaml
interaction:
  test:
    description: "Run all tests"
    command: "cargo test"
    runner: local
    tags: [test]
    subcommands:
      unit:
        description: "Unit tests only"
        command: "cargo test --lib"
        runner: local
      integration:
        description: "Integration tests (requires Docker)"
        command: "cargo test --test '*' -- --test-threads=1"
        runner: local
  build:
    replace:
      - step: "Build release binaries"
        run: "cargo build --release"
  lint:
    description: "Run clippy"
    command: "cargo clippy --all-targets -- -D warnings"
    runner: local
    tags: [quality]
  fmt:
    description: "Format code"
    command: "cargo fmt"
    runner: local
    tags: [quality]
  check:
    description: "Type-check without building"
    command: "cargo check"
    runner: local
    tags: [quality]
```

### Python
```yaml
interaction:
  shell:
    description: "Open shell"
    service: app
    command: /bin/bash
  test:
    description: "Run tests"
    service: app
    command: uv run pytest
  migrate:
    description: "Run database migrations"
    service: app
    command: uv run python manage.py migrate
```

### Node.js
```yaml
interaction:
  shell:
    description: "Open shell"
    service: app
    command: /bin/sh
  test:
    description: "Run tests"
    service: app
    command: pnpm test
  dev:
    description: "Start dev server"
    service: app
    command: pnpm dev
```

### Ruby/Rails
```yaml
interaction:
  shell:
    description: "Open shell"
    service: app
    command: /bin/bash
  rails-console:
    description: "Rails console"
    service: app
    command: bundle exec rails console
  test:
    description: "Run tests"
    service: app
    command: bundle exec rspec
```

### Database Services
```yaml
interaction:
  db:
    description: "PostgreSQL console"
    service: postgres
    command: psql -U ${POSTGRES_USER:-dev} -d ${POSTGRES_DB:-devdb}
  redis:
    description: "Redis CLI"
    service: redis
    command: redis-cli
```

## Invalid Field Reference

The following fields are NOT valid in dva.yml. Use the correct equivalents:

| Invalid Field | Correct Equivalent | Notes |
|-------------------|--------------------|---------|
| `host_command: "cmd"` | `command: "cmd"` + `runner: local` | Host commands use `runner: local` |
| `compose_up: { tags: [infra] }` | `plans.<name>.entries[].services` | Resolve service tags to explicit plan service names. |
| `compose_logs: { services: [svc], follow: true }` | `command: "docker compose logs -f svc"` + `runner: local` | For reserved `logs` command, use `replace:` hook instead |
| `endpoints: [...]` in interaction | Top-level `endpoints:` section | Use named-keys format: `{name}: { url: ..., label: ... }` |
| `echo 'Run: ...'` as command | Actual command + `runner: local` | Always execute, never just echo instructions |
| `service: local` | `runner: local` (no `service:`) | Host commands use `runner: local`, not `service: local` |
| `shell: true` (on host commands) | `runner: local` (no `shell: true`) | `runner: local` already executes via shell. Keep `shell: true` only for container commands needing shell interpolation |
| `profiles:` outside a plan entry | `plans.<plan>.entries[].profiles` | Select Compose profiles on the plan entry that owns the Compose runner. `modes.*.compose_profiles` is the legacy migration-only shape. |
| top-level `compose:` or `stack.<entry>.compose` | `stack.<entry>.runners.compose` | Use named runners |
| `lifecycle:` | `stack:` | Use `stack:` |

### Subproject Consistency

Imported or directly executed subproject dva.yml files MUST follow the same rules as the root:
- `version:` is optional and is **not** compared to root — DVA checks each file's floor
  against the running binary independently, so do not require the two to agree
- Same format rules apply (stack, runner:local, no echo wrappers)
- Declared-only subprojects without import entries (`import` omitted or `import: {}`) may be initialized later

### Provision Step Fields

`compose_up:`, `compose_exec:`, and `compose_run:` are valid provision step fields for direct
Compose subcommands. The command portions of `compose_exec:` and `compose_run:` are tokenized
with the same quote-aware rule as `run:` with `shell: false`; for example,
`compose_exec: "web sh -c 'echo a b'"` passes `echo a b` as one argument.

These fields and `run:` are not interchangeable: compose fields select a Compose subcommand,
while `run:` follows the configured runner. Use the field that expresses the intended execution
path rather than translating one form into the other.

### env_file Format

```yaml
env_file:
  files:
    - path: .env.example
      required: true
    - path: .env
      required: false
      sops_source: .env.enc
```

`sops_source` names the sops-encrypted file (committed) that produces the plaintext `path`
(gitignored). It never affects loading, so omitting it does not break `up` or `run` — it only
makes `dva config env edit/unseal/reseal/seal/show` refuse with `no_encrypted_env_entry`. When the
project root has `.sops.yaml`, a `*.enc` / `*.sops.*` file, or `secrets.sources.*.sops`, declare
`sops_source` on the env_file entry that file decrypts to. Without such evidence, omit it: a
`sops_source` pointing at a file that does not exist is a false declaration.

### Commonly Misused Fields

These fields ARE valid but are frequently used incorrectly:

- **`shell: true`** — Valid. Enables shell interpolation for multi-line or piped commands. Use when command contains `&&`, `||`, `|`, or shell variables.
- **`compose: { method: "up", profiles: [] }`** — Valid. Controls how DVA invokes docker compose for this command.
- **`environment:`** in interaction — Valid. Per-command environment variable overrides. On the
  compose path these reach the **container**: DVA injects the merged declared environment as
  `-e KEY=VALUE` on every compose subcommand that accepts it (`run`, `exec`, including `steps:`
  which always builds `exec`). `up` — the method used when `profiles:` is configured — has no
  `-e` flag and is excluded, as is kubectl (`kubectl exec` has no env flag). What crosses is the
  whole merged variable set — `env_file`, global `vars`, `environment:`, site vars, plan vars,
  `--var`, and the command's own `environment:` — but only keys that were declared somewhere:
  an OS value overrides a declared key, it does not add one, so undeclared host variables stay
  out. `DVA_*` is excluded. A declared key overrides the image's own value — declaring `PATH`
  replaces the container's `PATH` on exec.

## Validation

```bash
# Validate using DVA CLI
dva validate

# Validate specific file
DVA_FILE=path/to/dva.yml dva validate

# Validate against schema directly
# Schema location: internal/config/schema.json
```

## Lifecycle CLI Commands

There is one lifecycle surface, and a plan name is how you aim it. `dva stack`, `dva app`,
`dva infra`, and `dva clean` were removed in docs/43 — the same verb no longer means three
different things depending on which noun preceded it.

Bare `dva up` uses `default_plan`, or the only plan as an implicit default. With no `plans:`
it starts every declared stack entry; with several plans and no `default_plan` it refuses.

```bash
dva up                    # Start the no-name selection described above
dva up web                # Start the plan named `web`
dva up web --no-wait      # Skip readiness waiting
dva up web --force        # Proceed past a failing precondition
dva up web --var KEY=val  # Override a plan variable
dva stop web              # Stop, preserving state for a fast restart
dva down web              # Tear down
dva down web --volumes    # Also remove volumes
dva down web --purge      # Remove volumes, images, and provision markers (replaces `dva clean`)
dva restart web           # Stop then start
dva build web             # Build the plan's entries (native `build:` and compose builds)
dva logs web              # Tail the plan's entries
dva status                # Show entry statuses
```

Every one of these runs the `interaction:` hooks (before/replace/after) for its command name
where the command is hookable, then delegates to the orchestrator. Entries run in `order:`
sequence, with tag filtering (`--tags`/`-T`, `--exclude-tag`) and mode filtering (`-M`)
applying throughout. Exports from earlier entries reach later ones via environment
accumulation.

**Stop vs down:** `stop` sends SIGTERM and leaves PID and log files in place, so the next
`up` is a fast restart. `down` tears the resources down; `--purge` additionally removes
volumes, images, and provision markers, and prompts before doing so unless `--force` is
given.

`--purge` is a flag rather than a `clean` command, which means it has no `interaction:` key
to hang a hook on. A config that had `interaction.clean.before` must move that step
elsewhere — `dva config validate` names the removal rather than silently reinterpreting the
key as a standalone command.

### Typical Development Flow

```bash
dva up                   # 1. Start the default plan (infra + apps together)
# ... develop ...
dva restart web          # 2. Restart after changes
dva logs web             # 3. Watch output
dva down web --purge     # 4. Full teardown including volumes and markers
```

## See Also

- `examples/` — Complete configuration examples by use case
- `internal/config/schema.json` — Canonical JSON schema
