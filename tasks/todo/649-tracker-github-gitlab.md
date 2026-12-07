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

- `internal/tracker/github` and `internal/tracker/gitlab` (or one package per
  provider under `internal/tracker`): find by exact `dva-fp-…` label, create with
  labels and body, comment, reopen, status, state mapping to open/closed.
- HTTP client: system trust store plus `ca_file`, `HTTPS_PROXY`/`NO_PROXY`, token
  only in the Authorization (or `PRIVATE-TOKEN`) header, never in URLs or logs;
  error bodies redacted and capped at 512 bytes.
- Marker re-check on every found item (body contains the marker line).
- Tests use `httptest` servers with recorded response shapes; no live tracker.

Depends on TASK-648. Grades: implementation standard; independent review strong.

## Completion Criteria

- [ ] github and gitlab are accepted provider values with their documented settings | verify: `/usr/bin/grep -q "\"gitlab\"" internal/config/schema.json`
- [ ] Both adapters find by the exact dva-fp label, re-check the body marker, create, comment, reopen and read status, and map states to open or closed | verify: human — the httptest adapter tests for both providers pass in branch CI
- [ ] A custom base_url (Enterprise Server, self-managed) and ca_file are honoured, and plain http outside loopback is refused without insecure_http | verify: human — the base_url and TLS tests pass in branch CI
- [ ] The token appears only in the auth header: never in a URL, log line, error, preview or receipt | verify: human — the token-leak tests pass in branch CI, asserting on captured requests and all outputs
- [ ] USAGE.md documents both providers with a self-hosted example | verify: `/usr/bin/grep -q "provider: gitlab" USAGE.md`
