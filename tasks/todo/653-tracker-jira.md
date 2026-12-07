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
- find by JQL `labels = "dva-fp-…"` within the project: Cloud through
  `POST /rest/api/3/search/jql`, Data Center through `GET /rest/api/2/search`.
  Marker re-check, create, comment, status mapped from status category (done →
  closed, others → open).
- JQL results lag the index, so the adapter declares an index-lagged find: the
  post-create confirmation reads the new id with `GET issue`, and duplicate-open
  detection is left to the next run's find.
- Reopen uses `jira.reopen_transition` (a workflow transition name); `on_closed:
  reopen` without it is a validation error. `check` verifies CREATE_ISSUES and,
  when reopen is configured, TRANSITION_ISSUES.
- Same TLS, proxy and token-leak rules as TASK-649.

Depends on TASK-648. Grades: implementation standard; independent review strong.

## Completion Criteria

- [ ] jira is an accepted provider with deployment cloud or data_center | verify: `/usr/bin/grep -q "data_center" internal/config/schema.json`
- [ ] Data Center uses REST v2 with Bearer PAT and wiki body; Cloud uses REST v3 with email plus API token and ADF body | verify: human — the httptest tests for both deployments pass in branch CI
- [ ] find uses an exact label JQL query on /rest/api/3/search/jql (Cloud) or /rest/api/2/search (Data Center) and re-checks the marker; state maps from status category; create is confirmed by GET issue on the new id | verify: human — the find, confirmation and state mapping tests pass in branch CI, asserting the request paths
- [ ] Reopen runs the configured reopen_transition; on_closed reopen without reopen_transition is a validation error | verify: human — the jira reopen and validation tests pass in branch CI
- [ ] USAGE.md documents provider jira for both deployments | verify: `/usr/bin/grep -q "provider: jira" USAGE.md`
