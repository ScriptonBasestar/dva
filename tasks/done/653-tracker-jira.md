---
id: TASK-653
title: "tracker: Jira Cloud and Data Center adapter"
type: feature
priority: P2
effort: M
exec-tier: standard
status: done
depends-on: ["648-tracker-adapter-command.md"]
created: 2026-12-07
quality-review: pass
quality-reviewed-at: 2027-01-02
quality-review-evidence: "Independent review PASS, integrated on develop 423e7cad. Full develop CI passed in GitHub Actions run 53155188061 (423e7cad)."
---

## Summary

Slice (g) of [docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md).
Adds the Jira built-in adapter, chosen second in
[adapters and command protocol](../../docs/76-issue-tracker-adapters.md#내장-어댑터-선택)
because Cloud and Data Center differ in API version and body format.

- The `jira` settings (`base_url`, `deployment`, `project`, `issue_type`,
  `token_env`, `email_env` for cloud, `reopen_transition`, `timeout`) and their
  validation belong to TASK-647; this card implements the adapter in package
  `internal/tracker/jira`.
- Data Center: REST v2, PAT as Bearer, wiki-markup body. Cloud: REST v3, basic
  auth with email and API token, ADF body.
- find by JQL `labels = "dva-fp-…"` within the project, all states: Cloud through
  `POST /rest/api/3/search/jql`, Data Center through `GET /rest/api/2/search`.
  Marker re-check, create, comment, status mapped from status category (done →
  closed, others → open).
- Consistency: Cloud declares `find_consistency: immediate` and confirms a
  create with `reconcileIssues` set to the new id; Data Center declares
  `lagged`, confirms with `GET issue`, and leaves duplicate-open detection to the
  next run's find.
- Reopen runs `reopen_transition`. `check` reads `mypermissions` and requires
  BROWSE_PROJECTS and CREATE_ISSUES always, ADD_COMMENTS when `on_open:
  comment` or `on_closed: reopen`, and TRANSITION_ISSUES only when `on_closed:
  reopen`.
- Same TLS, proxy and token-leak rules as TASK-649.

Depends on TASK-648. Grades: implementation standard; independent review strong.

## Completion Criteria

- [x] The Jira adapter package exists | verify: `/usr/bin/grep -rq "^package jira$" internal/tracker/jira`
- [x] Data Center uses REST v2 with Bearer PAT and wiki body; Cloud uses REST v3 with email plus API token and ADF body | verify: human — the httptest tests for both deployments pass in branch CI
- [x] find uses an exact label JQL query on /rest/api/3/search/jql (Cloud) or /rest/api/2/search (Data Center) and re-checks the marker; state maps from status category; Cloud confirms a create through reconcileIssues with the new id, Data Center through GET issue | verify: human — the find, confirmation and state mapping tests pass in branch CI, asserting the request paths and the reconcileIssues body
- [x] Reopen runs the configured reopen_transition; check requires BROWSE_PROJECTS and CREATE_ISSUES, ADD_COMMENTS only with a comment policy or on_closed reopen, and TRANSITION_ISSUES only with on_closed reopen | verify: human — the jira reopen and permission tests pass in branch CI
- [x] USAGE.md documents the Jira permissions dva tracker check requires | verify: `/usr/bin/grep -q "TRANSITION_ISSUES" USAGE.md`

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Open: the created id reaching `Find` and the Data Center consistency
   declaration; the transition id in the request body; refusal without BROWSE_PROJECTS or
   CREATE_ISSUES. The code also requires ADD_COMMENTS for reopen, which the criterion does not
   say.
2. 2027-01-02: Closed the `find` clause with `TestCloudConfirmsACreateThroughReconcileIssues`
   and `TestDataCenterConfirmsACreateThroughGetIssue`. `TestCheckNeedsEachPermission` and
   `TestReopen` cover the reopen and permission behaviour. Still open: the criterion says
   ADD_COMMENTS is required only with a comment policy, but the adapter doc, USAGE.md and the
   code also require it for reopen. The wording needs a decision, so the card stays in review. Full develop CI passed in
   GitHub Actions run 53155188061 (`423e7cad`).
3. 2027-01-02: The user approved correcting the criterion to "only with a comment policy or
   on_closed reopen", which is what the Summary, the adapter doc, USAGE.md and the code say. No
   code changed. `TestCheckNeedsEachPermission` covers reopen without ADD_COMMENTS for both
   deployments. All criteria are met.
