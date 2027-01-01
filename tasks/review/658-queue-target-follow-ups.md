---
id: ISSUE-658
title: "Queue replacement hides why an older request stays pending"
type: bug
priority: P2
effort: M
exec-tier: strong
status: review
ownership: local
severity: medium
discovered-in: "first use and independent review of ci.queue_target (26efe1ef)"
discovered-at: 2026-12-26
created: 2026-12-26
---

## Summary

`ci.queue_target` replaces an older optional pending request from any worktree. In first use an older request
of the same target and profile stayed pending because two env files differed: its folder had a local `.env` and
the newer folder did not, and its `.env.example` came from another branch. Nothing says so: intake reports `replacement.enabled: true` and
`dva ci queue explain` reports only `requires_pair_verification`.

## Reproduction

1. Declare a non-required `env_file` without `include_in_ci: false`, and `queue_target: develop`.
2. Queue an optional `latest-pending` profile for a develop commit from a folder that has the file.
3. Queue the same profile for a newer develop commit from a folder without the file.
4. Both requests stay pending, and no output names the env file as the cause.

## Expected vs Actual

- Expected: intake and `queue explain` list same-group requests that were kept, each with its reason, such as the
  env file locations that differ.
- Actual: replacement looks enabled, while both runs stay queued.

## Related findings

- A tracked `env_file` is read from the submitting folder instead of the pinned commit. A folder on another
  branch therefore records different content than the commit it queues, and that also blocks replacement. The
  `.env.example` above is such a case. The drain measures and loads env files from that folder too, so intake and
  drain must change together; otherwise the request ends as `env_file_drift`.
- A pinned request of a profile with only `queue_expire_after` reports `pinned_without_latest_policy`; the
  accurate reason is `policy_not_enabled`.
- In a `queue_target` group, an implicit request without a purpose under the older `queue_supersede_pending` may replay a previous
  cancellation and exit 1.
- `schema.json` accepts branch names that the Go check rejects (`a..b`, `a.lock`, `refs/…`, a component ending in `.`), and the Go check accepts `HEAD`.
- `sameReplacementScope` ignores `FederationScope` and `Executor`. This predates the target setting.

## Completion Criteria

- [ ] Intake and `queue explain` name the kept same-group request and every differing env file location, never the content | verify: human — a new `internal/cirun` test repeats the reproduction above and passes
- [x] Intake and drain both take a tracked `env_file` from the pinned commit | verify: human — a new `internal/cirun` test submits from a folder on another branch and passes
- [x] The other findings are fixed, or each is closed here with its reason | verify: human — compare the list above with the change

## Resolution

The new tests compile (`go vet`) but were not run.

- Env files: `55e7798e` already named the kept requests on a recorded intake and in `queue explain`. A submission
  refused by a pending limit still said nothing; it now reports the same `retained_env_differences`. A refused
  submission has no record, so a later `queue explain` of the older request cannot name it.
  Test: `TestKeptRequestsNameDifferingEnvFiles`.
- Tracked `env_file`: `55e7798e` reads it from the pinned commit in intake and drain.
  Added `TestTrackedEnvironmentIgnoresSubmittingBranch`, which submits from another branch.
- Reason text: a pinned request with only `queue_expire_after` now reports `policy_not_enabled`.
- Purpose replay: only an optional or transferable required request can return an earlier cancellation. A request
  without a purpose is recorded again. Test: `TestTargetGroupRecordsRequestWithoutPurposeAgain`.
- Branch names: the schema now rejects the listed names and Go rejects `HEAD`.
  `TestCIQueueTargetValidation` checks both against one list.
- `sameReplacementScope`: already compares `Executor` and `FederationScope`. Added
  `TestReplacementScopeSeparatesExecutors`.

## 소유권 — 이 저장소다

큐 접수·대체 판정과 `env_file` 기록은 모두 DVA 코드이므로 이 저장소에서 고친다.

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Criteria 2 and 3 are covered. Open: no test asserts the differing env file
   locations on recorded intake and in `queue explain`.
