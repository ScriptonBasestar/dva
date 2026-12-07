---
id: TASK-653
title: "tracker: Jira Cloud and Data Center adapter"
type: feature
priority: P2
effort: M
exec-tier: standard
status: todo
depends-on: ["648-tracker-adapter-command.md"]
created: 2026-12-07
---

## Summary

Slice (g) of [docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md).
Adds the Jira built-in adapter, chosen second in
[adapters and command protocol](../../docs/76-issue-tracker-adapters.md#내장-어댑터-선택)
because Cloud and Data Center differ in API version and body format.

- `jira` provider settings: `base_url`, `project` key, `issue_type`,
  `deployment: cloud|data_center`, `token_env`, and `email_env` for Cloud.
- Data Center: REST v2, PAT as Bearer, wiki-markup body. Cloud: REST v3, basic
  auth with email and API token, ADF body.
- find by JQL `labels = "dva-fp-…"` within the project, marker re-check, create,
  comment, transition-based reopen only when a reopen transition is configured,
  status mapped from status category (done → closed, others → open).
- Same TLS, proxy and token-leak rules as TASK-649.

Depends on TASK-648. Grades: implementation standard; independent review strong.

## Completion Criteria

- [ ] jira is an accepted provider with deployment cloud or data_center | verify: `/usr/bin/grep -q "data_center" internal/config/schema.json`
- [ ] Data Center uses REST v2 with Bearer PAT and wiki body; Cloud uses REST v3 with email plus API token and ADF body | verify: human — the httptest tests for both deployments pass in branch CI
- [ ] find uses an exact label JQL query and re-checks the marker; state maps from status category | verify: human — the find and state mapping tests pass in branch CI
- [ ] on_closed reopen without a configured reopen transition is a validation error | verify: human — the jira validation test passes in branch CI
- [ ] USAGE.md documents provider jira for both deployments | verify: `/usr/bin/grep -q "provider: jira" USAGE.md`
