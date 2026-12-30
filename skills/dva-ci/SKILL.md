---
name: dva-ci
description: "Select, configure, inspect, or run declared DVA CI profiles. Use for CI migration, result reuse, budgets, or overlapping runs."
allowed-tools: [Bash, Read, Grep, Glob]
---

# DVA CI

For CI discovery, map direct and indirect dependencies, dynamic imports, fixtures,
configuration, tool versions and runtime inputs. Explain broad directory inputs.
Verify relevant changes invalidate the affected check and unrelated changes do not.
Preserve required full scope and operation approval boundaries. Reuse evidence only
when its declared inputs, tools, environment and contract match.

Use project-owned checks through the supervised `dva ci` runtime. Read
[execution rules](references/execution.md) for host eligibility, budgets, contention, and results.
Check selection and scope belong to `quality:verification-workflow` and the
project's acceptance contract. Use [scope routing](references/languages.md)
when a technical verification method is needed.

When a project adopts the shared CI standard, follow the portable
[standard CI reference](references/standard-contract.md) for required
entrypoints and machine-readable evidence. Discover available entrypoints with
`dva ci --list`; use `dva ci <name> --plan` to inspect resolved
scope before execution. Preserve product-specific prerequisites and gates.
Event names are not automatic hooks. A bare `dva ci` shows help. Name the
entrypoint or profile explicitly in scripts and hooks.
For slow CI, repeated setup or feedback-time targets, use the
[performance workflow](references/performance.md) to inspect existing receipts and group related fixes.
Use `dva ci history --timing-summary` for recorded timings and `dva ci stats` for descriptive distributions.
Use `dva ci show <id>` or `dva ci compare <before> <after>` for local detail. Detected agents receive compact JSON by default.
For the full standard definition or an unabridged receipt, use `--json`.
Where host policy supports it, `--json --compact` preserves all fields on one line.
Use `--summary` for reduced detail and `--max-rows` for displayed rows. For a single stats metric, use `--target-duration 30s --fields duration_goal` with the project's actual goal. History and stats use `--limit` for query size.
For example, `dva ci queue list --review --summary --compact --max-rows 5` bounds the displayed review groups.
Use `dva ci history --profile dev --timing-summary --json --compact` for a complete timing document on one line.
Keep current required
gates until the project's acceptance contract adopts a split.

## Discover and execute

1. Identify the checks due now from the project's acceptance contract. Run
   required gates at their declared checkpoints and honor explicit requests
   for individual commits. Group discretionary checks across related changes.
2. Run checks needed for review before or alongside it. For other expensive
   optional feedback, wait for a stable batch candidate, usually after review,
   fixes and the final push. Use a local commit when feedback is needed before
   publication or the workflow stays local. A failed push alone is no reason
   to submit another check.
3. Before optional submission, read `dva ci queue summary --json`. Check
   `forecast.classes` for the planned class's tail wait, `optional_action`,
   warnings and current host gates. A null estimate is unknown. On backlog
   risk, consolidate optional full checks at integration. Do not automatically
   retry a refusal or relabel discretionary work as required or user.
4. Check existing requests and evidence first. Reuse a matching request ID or
   verified result. Submit each missing optional check once for the stable
   candidate, preserving distinct inputs and comparison bases. Follow the
   [request and retry rules](references/execution.md#requests-and-retries).

Check `dva ci <entrypoint-or-profile> --plan` for `dispatch` and host policy before
running. Compact plans keep all step commands, conditions, dependencies and budgets.
Read `entrypoint` and `dispatch` for effective policy. If `dispatch.execution_timeout`
is absent, check `profile.timeout`. Compact plans omit matching `name` and profile
fields. Use `--plan --json` when checking what the project explicitly declared.
Inspect wrappers before ruling out tests. Use `--plan --json` for environment keys
or complete reuse declarations. Managed direct calls can wait for device capacity and join an identical
live request. See the shipped [contention and admission rules](references/execution.md#contention).
To classify a pinned asynchronous request without submitting it, pass the
literal CI arguments after `dva ci queue classify --`, for example
`dva ci queue classify -- full --queue --head <full-sha> --queue-purpose optional`.
Check `schema: dva-ci-classification/1` and `kind: queue-intake` in the JSON.
The command checks syntax only. Actual submission validates the candidate and profile.
For a pre-commit gate, use `dva ci <profile> --queue --staged --queue-purpose required`.
Check the [staged input and evidence rules](references/execution.md#staged-requests)
before submitting or reporting a result.
For a new AI `user` request, supply `DVA_CI_PURPOSE_REF=user:<instruction-id>`
using the actual instruction reference. Never invent an ID or include message text.
For asynchronous submissions, pass `--queue-purpose required` for mandatory
checks, `user` for checks explicitly requested by the user, or `optional` for
discretionary feedback. A required gate stays required on a low-priority
project. An agent-selected full run stays optional on a high-priority project.
Use the [queue controls](references/execution.md#queue-controls) to choose
priority, cancel your own unused requests or replace obsolete candidates.
When known, identify the trigger separately with
`DVA_CI_TRIGGER` (for example `agent` for agent-initiated feedback).
An `agent_queue_purpose_omitted` warning applies to future submissions. Keep
the returned ID and do not resubmit to change its purpose.
On `repository_pending_limit`, inspect `capacity.conflicts` and stop automatic
retries. Consolidate eligible work on the integrated candidate. Eligible local required and optional checks
default to `latest-pending`. Use `--head` to select the commit and `--policy all`
to pin an exact gate. User and release requests stay pinned. For the complete result, follow the original ID with
`dva ci queue result <id> --json`. Version 4 reports successor feedback only.
Do not enqueue a second copy while waiting. Read `state`, `intake`, `warnings`,
`reason` and `detail` from the submission. Exit 0 with `pending` or `running`
means no test result yet. If `warnings` contains `pending_review_incomplete` or
`interruption_incomplete`, stop automatic resubmission and inspect the existing
request and replacement state. Report the warning and keep the existing request
ID. Use `dva ci queue result` to verify a completed result.

For opt-in native step PASS reuse and fresh runs, follow
[the portable reuse evidence guidance](references/standard-contract.md#read-only-discovery-and-evidence). `full` evaluates the complete
declared scope and may reuse valid PASS evidence. Use `full --fresh` for the
same scope without result reuse. A project's declared `audit` may express that
contract with `fresh: true`. `--fresh` exports
`DVA_CI_FRESH=1`; project commands must also bypass their language test-result caches.
Never treat a reused result or an unrun external check as a new execution.

A caller-owned task budget is passed as `DVA_DEADLINE` (absolute RFC 3339 time)
or `DVA_TIME_BUDGET_SECONDS` (seconds, counted from the outermost dva's start).
Every step runs under min(its own budget, the deadline); an expired value is
refused before starting work (read-only commands such as `--lookup` still run,
and interactive commands on a terminal are not supervised). A failure (exit 124) naming `DVA_DEADLINE` or
`DVA_TIME_BUDGET_SECONDS` as the binding limit means the external budget ran
out: report "not verified", never a pass. See the shipped
[budget and ownership rules](references/execution.md#budget-and-ownership).

Use `dva ci <profile> --lookup --json` to inspect current per-step coverage without
executing checks or writing CI state. A successful query is not a passing gate:
inspect `covered` and every step's state. Read the
[portable lookup and evidence guidance](references/standard-contract.md#read-only-discovery-and-evidence)
before adopting explicit repository-scope reuse; checkout isolation remains the default.

1. Run `dva version` and `dva ci --list`. Select an entry
   based on its declared purpose, stages and callers. For full `ci_profiles` records, use `dva manifest --json`.
   Use `dva ci <profile> --plan` to inspect declarations without loading
   the project environment. Use `--dry-run` for the resolved execution preview
   and `--lookup --json` for complete per-step reuse evidence.
2. Use `dva ci status` before starting expensive work. When a conflict provides
   a run ID, inspect it with `dva ci logs <run-id>`. Independent roots and different
   declared resource locks may run concurrently. Do not launch a second
   invocation to evade `busy`.
3. Check every reachable command against the
   [host execution rules](references/execution.md#budget-and-ownership), including
   Make targets, scripts and child profiles. On development hosts, agents run
   build, compile, lint, format and static checks. Use a declared narrow entry
   point when the selected profile includes tests. Check its effective timeout in
   the plan or manifest and record evidence for the scope that actually ran.
   For registered host providers, use the same portable
   [scope and evidence guidance](references/standard-contract.md#read-only-discovery-and-evidence);
   static-only results do not establish a full gate.
4. `dva ci --project <child> <profile>` uses that child's config and environment.
   `dva ci --subproject <child> <profile>` keeps the root's profile and exports
   the declared child name as `DVA_CI_SUBPROJECT` for root steps that scope a
   shared check to one child.
   Native `child_ci: independent-root` is a separate explicit composition option;
   use the execution contract rather than clearing parent metadata or duplicating
   child checks. Omission keeps nested CI rejection.
5. Report the run ID, profile, result, per-step and total elapsed time, and
   unexecuted checks. Keep cold and warm observations separate. A
   timeout, busy result, cancellation, or changed input is not passing evidence.

## Configure or migrate

For standard CI, declare the required entrypoints at `ci.dev`, `ci.commit`,
`ci.integrate`, and `ci.full`, then select reusable `ci.checks` in those
entries. Optional named groups belong under `ci.profiles`. See the
[standard contract](references/standard-contract.md) and
[configuration reference](references/configuration.md). Legacy profile-only
configuration remains supported. Keep leaf tool
commands in their owning project; move workflow ordering into DVA. Make aliases
point to DVA, never back into the same alias. Existing native receipt protocols
may require a temporary adapter: document that limitation and retain their
evidence until the consumer accepts DVA receipts. Do not call an adapter a
completed orchestration migration.

The four names are required only when `ci.contract: standard` is declared.
Their meanings and lack of automatic inclusion are in the shipped portable
reference. This DVA contract does not require adopting engineering-definer.

Preserve every required gate when splitting profiles. Moving a
gate to full requires updating the project's acceptance contract, not silently
skipping it to meet a budget. No tests should run in watch mode, wait for input,
install missing dependencies, or reset caches as routine commit verification.

Validate with `dva config validate` and inspect the manifest after changes. Test
new execution behavior in disposable fixtures before using expensive real gates.
Change canonical `skills/` sources and regenerate/install through DVA's supported
workflow; never patch installed skill copies directly.

For project-owned build/quality tool preparation, follow the `dva-config` skill
and its [project-local tooling reference](../dva-config/references/project-local-tooling.md); keep bootstrap and gate outcomes separate.

### Initial CI setup

Inspect logical CPU and available memory, step dependencies, existing worker settings,
and command-level parallel flags before proposing a profile. Start with one heavy stage
at a time and build workers capped by logical CPU count and four; use at most two below 8 GiB and one below 4 GiB.
If memory is unknown, record that fact and use the conservative initial value 1. Record
measurements separately from estimates. Put machine-specific `tool_jobs` in local
`dva.override.yml`, preserve existing user settings, and never overwrite them
automatically. Keep `RUST_TEST_THREADS=1` unless DB, ports, files, global state, and
rate-limit sharing are proven isolated; then set step-level `RUST_TEST_THREADS` within
the selected worker budget. Preserve all required test coverage when splitting
collision suites, record shared isolation conditions in shared config and existing docs, and compare serial and selected
values with separate cold and warm timings and failure counts.
