---
id: TASK-649
title: "tracker: GitHub and GitLab issue adapters"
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

Slice (c) of [docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md).
Adds the GitHub Issues and GitLab Issues built-in adapters chosen in
[adapters and command protocol](../../docs/76-issue-tracker-adapters.md#내장-어댑터-선택):
public versioned REST, token from an environment variable, self-hosted
deployments (GitHub Enterprise Server, GitLab self-managed) through `base_url`.

Scope:

- Packages `internal/tracker/github` and `internal/tracker/gitlab`: find, create
  with labels and body, comment, reopen, status, state mapping to open/closed.
  Both declare `find_states: all` and `find_consistency: immediate`. The
  `github` and `gitlab` settings and their validation belong to TASK-647; this
  card adds the adapters only.
- find uses the issue list endpoints with an exact label filter, never the search
  API (its index lags): GitHub `GET /repos/{o}/{r}/issues?state=all&labels=<fp>`
  with pull requests dropped, GitLab `GET /projects/:id/issues?labels=<fp>` with
  no `state` (all states).
- find reads every page (follow the `Link` header on GitHub, `X-Next-Page` or
  `Link` on GitLab) so closed items beyond the first page are not missed.
- GitHub drops labels silently when the token lacks push access. `check` fails
  with `auth` when the repository reports `permissions.push: false`, and only
  warns when the response has no `permissions` field (GitHub App installation
  tokens: not confirmed to report it), because the create-response label check
  is the authoritative guard. `--report` runs `check` first, so the same rule
  applies there. GitLab `check` requires
  access level 15 (Planner) or higher, the minimum that may set labels on a new
  issue (Reporter on versions without Planner). After create, the response
  must carry the fingerprint label, and the re-find must return the new item;
  otherwise the outcome is an `invalid` error carrying the new issue URL.
- HTTP client: system trust store plus `ca_file`, `HTTPS_PROXY`/`NO_PROXY`, token
  only in the Authorization (or `PRIVATE-TOKEN`) header, never in URLs or logs;
  error bodies redacted and capped at 512 bytes.
- Marker re-check on every found item (body contains the marker line).
- Tests use `httptest` servers with recorded response shapes; no live tracker.

Depends on TASK-648. Grades: implementation standard; independent review strong.

## Completion Criteria

- [x] The GitHub adapter package exists | verify: `/usr/bin/grep -rq "^package github$" internal/tracker/github`
- [x] The GitLab adapter package exists | verify: `/usr/bin/grep -rq "^package gitlab$" internal/tracker/gitlab`
- [x] The GitHub find uses the issue list endpoint over all states | verify: `/usr/bin/grep -rq "state=all" internal/tracker/github`
- [x] Both adapters find through the issue list endpoint with an exact dva-fp label filter over all states (never the search API), re-check the body marker, create, comment, reopen and read status, and map states to open or closed | verify: human — the httptest adapter tests for both providers pass in branch CI, asserting the request path and query
- [x] A GitHub create response without the fingerprint label, or a re-find that misses the new item, is an invalid error with the issue URL; check fails on permissions.push false (GitHub) or below access level 15 (GitLab), and a GitHub response without a permissions field is a warning, not a failure, in both dva tracker check and --report | verify: human — the label-drop and permission tests pass in branch CI
- [x] find returns every matching item across pages: with more closed items than one default page (GitHub 30 per page, GitLab 20 per page) the adapter follows the next-page links and the idempotency key covers all closed ids | verify: human — the pagination tests for both providers pass in branch CI
- [x] A custom base_url (Enterprise Server, self-managed) and ca_file are honoured, and plain http outside loopback is refused without insecure_http | verify: human — the base_url and TLS tests pass in branch CI
- [x] The token appears only in the auth header: never in a URL, log line, error, preview or receipt | verify: human — the token-leak tests pass in branch CI, asserting on captured requests and all outputs
- [x] USAGE.md documents the token permissions dva tracker check requires for GitHub (push) and GitLab (Planner or higher) | verify: `/usr/bin/grep -q "permissions.push" USAGE.md`

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Open: a valid `Status` read for both providers; the missing-permissions
   warning through the CLI; the key over closed ids from several pages; GitHub `ca_file`
   wiring; token absence from the receipt and REST `--report` output.
2. 2027-01-02: Closed the open clauses with `TestStatusReadsTheIssue`,
   `TestTrackerCheckWarnsWithoutGitHubPermissions`, `TestCIReportWarnsWithoutGitHubPermissions`,
   `TestIdempotencyKeyCoversEveryPage`, `TestCIReportErrorHidesTheGitHubToken` and
   `TestTrackerCheckErrorHidesTheGitHubToken`. The command-level token tests use GitHub only. Full develop CI passed in
   GitHub Actions run 53155188061 (`423e7cad`).
