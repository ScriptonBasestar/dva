---
id: TASK-649
title: "tracker: GitHub and GitLab issue adapters"
type: feature
priority: P2
effort: M
exec-tier: standard
status: todo
depends-on: ["648-tracker-adapter-command.md"]
created: 2026-12-07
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
- find uses the issue list endpoints with an exact label filter, never the search
  API (its index lags): GitHub `GET /repos/{o}/{r}/issues?state=all&labels=<fp>`
  with pull requests dropped, GitLab `GET /projects/:id/issues?labels=<fp>` with
  no `state` (all states).
- GitHub drops labels silently when the token lacks push access. `check` fails
  unless the repository reports `permissions.push`; GitLab `check` requires
  Reporter access or higher. After create, the response must carry the
  fingerprint label, and the re-find must return the new item; otherwise the
  outcome is an `invalid` error carrying the new issue URL.
- HTTP client: system trust store plus `ca_file`, `HTTPS_PROXY`/`NO_PROXY`, token
  only in the Authorization (or `PRIVATE-TOKEN`) header, never in URLs or logs;
  error bodies redacted and capped at 512 bytes.
- Marker re-check on every found item (body contains the marker line).
- Tests use `httptest` servers with recorded response shapes; no live tracker.

Depends on TASK-648. Grades: implementation standard; independent review strong.

## Completion Criteria

- [ ] The GitHub adapter package exists | verify: `/usr/bin/grep -rq "^package github$" internal/tracker/github`
- [ ] The GitLab adapter package exists | verify: `/usr/bin/grep -rq "^package gitlab$" internal/tracker/gitlab`
- [ ] github and gitlab are accepted provider values with their documented settings | verify: human — the provider schema and validation tests pass in branch CI
- [ ] Both adapters find through the issue list endpoint with an exact dva-fp label filter over all states (never the search API), re-check the body marker, create, comment, reopen and read status, and map states to open or closed | verify: human — the httptest adapter tests for both providers pass in branch CI, asserting the request path and query
- [ ] A GitHub create response without the fingerprint label, or a re-find that misses the new item, is an invalid error with the issue URL; check fails without push permission (GitHub) or below Reporter (GitLab) | verify: human — the label-drop and permission tests pass in branch CI
- [ ] A custom base_url (Enterprise Server, self-managed) and ca_file are honoured, and plain http outside loopback is refused without insecure_http | verify: human — the base_url and TLS tests pass in branch CI
- [ ] The token appears only in the auth header: never in a URL, log line, error, preview or receipt | verify: human — the token-leak tests pass in branch CI, asserting on captured requests and all outputs
- [ ] USAGE.md documents both providers with a self-hosted example | verify: `/usr/bin/grep -q "provider: gitlab" USAGE.md`
