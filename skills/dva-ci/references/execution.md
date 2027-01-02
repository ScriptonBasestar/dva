# CI execution rules

## Budget and ownership

- Use `dva ci push` for local pushes. It selects `dev` unless the project declares
  `ci.profiles.push`. Inspect `dva ci --budget push` for effective limits.
- `commit` defaults to a 10s warning and a 30s timeout (hard maximum 10 minutes). Prepare dependencies explicitly
  before entering the profile; missing preparation must fail, not trigger an
  installation. Every operation inside the profile shares the deadline.
- Every executable profile has a finite effective timeout. Check the resolved
  value and its source in the plan or manifest. The
  [budget contract](https://github.com/ScriptonBasestar/dva/blob/master/docs/ci-budget.md)
  explains project overrides and inherited defaults.
- Follow host policy. Where authorized, run bounded `dva ci dev` and
  `dva ci commit` directly, including their declared fast tests. Use authorized
  CI or scheduled runners for other tests. Report unrun tests as
  "not verified (test not run)".
- Apply the active task and host time limits to allowed commands. A short
  timeout does not authorize a test, and a profile name does not establish its
  scope. Use the project's required gates and authorized evidence.
- Measure cold and warm runs separately. A slow cold run is still bounded;
  prepare dependencies explicitly before verification and record prerequisites.
- A timeout stops work and fails. Never report a reduced check set as full success.

## Requests and retries

Before running or submitting a check, inspect `dva ci status` and
`dva ci queue list`. If rows are omitted, use `dva ci queue list --json` to rule out duplicates.
Use `dva ci queue show <id>` for a candidate
request. Compare the repository, profile, scope, head, comparison base,
contract, inputs, tools and environment. If submission was interrupted,
reconcile the request before sending another.

- For matching pending or running work, keep the request ID and continue
  independent work. Managed direct calls share device admission and can join
  identical live work without appearing as asynchronous queue entries. Check
  `queue.role` for `leader` or `joined`. DVA verifies the key and inputs before
  sharing results. Preserve each distinct obligation when requests join.
- For completed work, use `dva ci queue result <id>` or the original receipt.
  Reuse a result only when the consuming gate accepts its scope and evidence.
  Check `dva ci <profile> --lookup --json` for all step reuse records.
- For a newer candidate, submit only checks still due. `latest-pending`
  replaces eligible pending required and optional requests by default. `latest-only` can also request
  interruption of eligible running optional work. Use it only for checks safe
  to interrupt. Keep user and SHA-specific gates pinned. A replacement supplies no
  direct evidence for the older candidate. Use `--policy all` if the exact SHA must pass.
  A profile may pin required checks with `queue_required_policy: all`. Pin comparison bases.
  Resubmit the integrated candidate once with that same policy and profile.

Check the existing request's state before retrying. The queue worker can
retry under its schedule and `max_attempts` using the same request ID.
Keep that ID while pending. Before another agent attempt, check the recorded
history across direct calls, push hooks and recovery. Apply the host's retry
limit to their combined history. Where
one automatic retry is allowed, require a recorded timeout or transient
environment failure and enough remaining budget. Stop on a quality failure,
unknown cause, missing history or exhausted limit. A new session, worktree
or equivalent commit does not reset the count.

## Queue controls

- Run `dva ci queue list --consolidation` to preview target replacements.
  DVA detects the primary checkout's same-name origin tracking branch.
  Set `ci.queue_target` if the integration branch differs. Submit a consolidated
  candidate after integration. A backlog refusal is not a request ID.
- In `queue explain`, inspect `intake_observation` for the pinned head and
  base, original intake path, purpose source and pending retry reason. An
  explicit head is distinct from a synchronous wait handoff. For a live retry
  keep the existing ID. Do not downgrade a mandatory gate to avoid waiting.
- A version 4 result follows `replacement_chain`. Check `effective_result`,
  `satisfied` and `resolved_head`. Only the executed candidate owns the proof.
  An unresolved link, failure or pending request does not satisfy feedback.


- Inspect `dva ci queue show <id>` before cancelling. Use
  `dva ci queue cancel <id> --own-session` for an exclusive local pending
  request from this session, regardless of purpose. For another session,
  shared, inherited or unknown ownership, show the repository, profile,
  commit, exact ID and impact in chat. Ask yes/no for that one ID. Only
  after an explicit yes use `dva ci queue cancel <id> --user-confirmed`.
  Never infer consent, cancel in bulk or loop over requests. Cancellation
  does not satisfy a required check.
- For a newer pending optional request, use `dva ci queue supersede --keep <id>`
  to replace eligible older ancestors of the same scope. Where authorized,
  `--include-running` requests cooperative interruption of eligible runs.
  Wait for cleanup confirmation before reporting cancellation.
- Check `replacement` at intake. With a replacement policy, `ci.queue_target`
  groups eligible integrated ancestors across worktrees. For one batch across
  worktrees before integration, use an allowed optional `--queue-series`.
  Pair `queue_debounce` with `queue_max_wait` to make work eligible at the
  earlier of the quiet period after the last change or the cap from first
  submission.
- Use the configured priority by default. An explicit `--priority` overrides
  the profile and device defaults for new requests. Existing requests retain
  their priority. Use `dva ci queue explain <id>` to inspect the last scheduling
  decision. `urgent` skips debounce and ranks first among eligible requests.
  Running work keeps its resources. Execution windows, CPU and memory checks,
  and concurrency limits still apply.

## Staged requests

Use `dva ci <profile> --queue --staged --queue-purpose required` to queue the
Git index before committing. Supply `--base <full-sha>` when the profile requires
a comparison commit. Use `user` for an explicitly requested check. DVA pins
this local request with `--policy all`. Omit `--head`, `--wait`, `--queue-series`
and `--executor`. See the [asynchronous request contract](https://github.com/ScriptonBasestar/dva/blob/master/docs/ci-queue-requests.md).

The snapshot contains the indexed version of each file, including partial
staging. Unstaged edits and untracked files are excluded. DVA rejects an index
tree identical to HEAD. The branch stays at its original commit.
Use `dva ci queue show <id>` to check `staged_tree`, `staged_parent` and
the snapshot commit `head`. Match the tree and parent to the intended inputs.
Use `dva ci queue result <id>` to verify the outcome. Pending and running
requests have no test result yet. Apply the project's evidence rules before
using a result for a later commit.

## Contention

Supervised CI currently requires a supported Unix host (macOS, Linux, or BSD).
Windows builds expose the command but fail explicitly before executing checks.

DVA locks the physical configuration directory that owns a profile. It resolves
symbolic links and uses the absolute path, so different profiles, invocation
paths, or a parent's `--project` invocation and the child's direct invocation
conflict when they have the same owner. Different repositories and worktrees can
therefore run independently.

Use `ci.profiles.<name>.locks` for a resource shared across otherwise independent
roots, such as a development database. Equal keys conflict for the same user and
machine; names, product relationships, and directory ancestry never imply a
shared resource. An unmanaged lock conflict returns `busy`. Managed direct
requests wait within the total budget and can join identical live work. A
superseded request provides no direct evidence for its own SHA. For scheduled work, `--queue`
submits a request and `--queue --wait <duration>` waits synchronously under
the schedule. See [device admission](https://github.com/ScriptonBasestar/dva/blob/master/docs/ci-device.md).

Do not delete lock files or kill another session's processes. The files are
durable lock locations, not evidence that a lock is held. By default a CI step cannot start
a nested `dva ci`: DVA passes protected parent-run metadata and rejects nesting
when the parent root lock and run ID are live. Malformed parent metadata and lock
lookup errors fail clearly; stale, well-formed metadata is ignored. Keep profile
steps as leaf tool invocations unless a native step explicitly adopts
`child_ci: independent-root`. That option composes the child's own profile under
the parent step deadline and cooperative worker ceiling, one live direct child
at a time. All ancestor locks and the issued scope are verified. Do not erase
tokens, retry busy results, or copy child checks into the parent.
See the [composition contract](https://github.com/ScriptonBasestar/dva/blob/master/docs/ci-child-composition-proposal.md)
for cancellation, OCI leaves, receipt edges and old/new compatibility.

## Parallel work

Declare every ordering dependency in `depends_on`. `max_parallel` bounds ready
steps; each tool must also honor an explicit worker budget. DVA exports
`DVA_CI_JOBS` for tool adapters. Shared databases, ports and generated directories
require isolation or explicit dependency edges. Do not parallelize clean with
build, or generated-file writers with checks of those files.

Go and Rust receive conservative worker defaults: `GOMAXPROCS=1`, Go `-p=1`,
and `RUST_TEST_THREADS=1`. If `tool_jobs` is omitted, DVA calculates
`max(1, floor(min(4, logical CPUs) / min(max_parallel, step count)))` once at
run start and supplies it to `DVA_CI_JOBS` and the default `CARGO_BUILD_JOBS`.
Explicit step environment settings take precedence over inherited environment
and the calculated default. `DVA_CI_JOBS` remains owned by DVA. Use
`tool_jobs: 1` to reproduce the previous build behavior. Build scripts
and custom test runners may ignore these variables and need their own limits.

## Evidence

Receipts and logs are local and may contain tool output. Do not publish them
automatically. Use run status rather than parsing a line that merely says PASS.
Different Git input at the start/end snapshots invalidates current-tree evidence.
This does not detect transient edits that are reverted between snapshots; use an
isolated checkout and avoid editing it during verification. A run against
a non-Git directory, or a root with zero Git inputs such as one under an
ignored path of an enclosing repository, has no Git attestation:
`available: false` with a `reason`. An available attestation records the
`HEAD` at run start as `commit` and whether the root's inputs differed from it
as `dirty` (submodule edits count; assume-unchanged and skip-worktree entries
do not); use them as a comparison baseline. Historical results are not reusable
solely because HEAD matches: dirty input, configuration and tool versions matter.
Only reuse a complete gate when its executing tool validates the evidence for
the current inputs. A DVA success receipt is historical evidence, not an
automatic reuse authorization or a replacement for a consumer's native receipt.

The runtime supervises process groups and cancels remaining work on failure or
deadline before releasing its locks. A forcibly killed supervisor releases its
OS locks, but lock recovery does not guarantee cleanup of surviving child
processes, including those still in its process group. Surviving workloads and
external Docker/remote resources need separate ownership and cleanup.

Old `machine.lock` files are ignored and never deleted automatically. Finish
existing runs and replace the binaries in use before switching; mixed old/new
supervisors are not supported.
