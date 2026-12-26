---
id: ISSUE-658
title: "Queue replacement hides why an older request stays pending"
type: bug
priority: P2
effort: M
exec-tier: strong
status: todo
ownership: local
severity: medium
discovered-in: "first use and independent review of ci.queue_target (26efe1ef)"
discovered-at: 2026-12-26
created: 2026-12-26
---

## Summary

`ci.queue_target` replaces an older optional pending request from any worktree. In first use an older request
of the same target and profile stayed pending because its folder had a local `.env` and the newer folder did not.
Keeping it is correct, but nothing says so: intake reports `replacement.enabled: true` and
`dva ci queue explain` reports only `requires_pair_verification`.

## Reproduction

1. Declare a non-required `env_file` without `include_in_ci: false`, and `queue_target: develop`.
2. Queue an optional `latest-pending` profile for a develop commit from a folder that has the file.
3. Queue the same profile for a newer develop commit from a folder without the file.
4. Both requests stay pending, and no output names the env file as the cause.

## Expected vs Actual

- Expected: intake lists same-group requests it kept, each with its reason, such as a different env file location.
- Actual: replacement looks enabled, while both runs stay queued.

## Related findings

- A tracked `env_file` is read from the submitting folder instead of the pinned commit. A folder on another
  branch therefore records different content than the commit it queues, and that also blocks replacement.
- A pinned request of a profile with only `queue_expire_after` reports `pinned_without_latest_policy`; the
  accurate reason is `policy_not_enabled`.
- An implicit request without a purpose under the older `queue_supersede_pending` may replay a previous
  cancellation and exit 1.
- `schema.json` accepts branch names that the Go check rejects (`a..b`, `a.lock`), and the Go check accepts `HEAD`.
- `sameReplacementScope` ignores `FederationScope` and `Executor`. This predates the target setting.

## Completion Criteria

- [ ] Intake and `queue explain` name the kept same-group request and the differing env file location, never its
      content.
- [ ] A tracked `env_file` is recorded from the pinned commit, with a test that submits from another branch.
- [ ] The other findings are fixed, or each is closed here with its reason.

## 소유권 — 이 저장소다

큐 접수·대체 판정과 `env_file` 기록은 모두 DVA 코드이므로 이 저장소에서 고친다.
