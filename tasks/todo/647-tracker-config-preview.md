---
id: TASK-647
title: "tracker: config schema, validation, fingerprint and offline preview"
type: feature
priority: P2
effort: M
exec-tier: standard
status: todo
created: 2026-12-07
---

## Summary

Slice (a) of the issue-tracker integration designed in
[docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md). Adds the
`tracker` block to dva.yml and everything that can be built and checked without a
network: schema, validation, fingerprint, marker, redaction and payload rendering,
and `dva tracker preview`. Nothing is sent in this slice.

Contract owners: [config and dedupe](../../docs/76-issue-tracker-config.md) for the
schema, validation rules, fingerprint and body; the design doc's "보안과 개인정보"
section for redaction and size caps.

Scope:

- `internal/config`: `TrackerConfig` structs, `schema.json` entries, merge rule
  (`provider` is structural, an override that changes it is a hard error), and the
  validation rules listed in the config doc. Validation reads no network and no
  environment values.
- New package `internal/tracker`: fingerprint (`v1-` + 24 hex), the ordered
  normalisation, marker line, label, title and body rendering, redaction (known
  values first, then patterns), size caps with a visible truncation note.
- `internal/config/reserved.go`: reserve `tracker`; run `make generate`.
- `internal/cli`: `dva tracker preview ci <run-id>` (renders from a recorded failed
  receipt, offline) and `dva tracker preview validate|doctor` (renders from the
  current results). Text and `--json`.

Out of scope: adapters, sending, `--report` flags (slices b, d, e).

Grades: implementation standard; independent review strong (redaction and
fingerprint stability are the security-relevant parts).

## Completion Criteria

- [ ] The schema declares the tracker block of docs/76-issue-tracker-config.md | verify: `/usr/bin/grep -q "\"tracker\"" internal/config/schema.json`
- [ ] dva validate rejects each invalid case the config doc lists (missing project_key, unknown provider, extra provider block, bad env-var name, token value key, plain http without insecure_http, empty or undeclared ci_failure profiles, out-of-range limits, reopen without a command reopen op) without network or env-value reads | verify: human — the tracker validation tests, one per listed case, pass in branch CI
- [ ] A module or override that changes tracker.provider is a hard merge error; other tracker keys deep-merge like other map sections | verify: human — the tracker merge tests pass in branch CI
- [ ] The fingerprint is v1- plus 24 hex over the documented fields with the documented normalisation order | verify: `/usr/bin/grep -rq "func Fingerprint" internal/tracker`
- [ ] The same failure seen from two checkout paths, or with different numbers and hex ids, yields one fingerprint | verify: human — the fingerprint stability tests pass in branch CI
- [ ] Redaction replaces resolved env-input values, the token variable value and secret-named variable values before size caps, then masks bearer tokens, private key blocks and password= forms; absolute paths become root-relative and no hostname is rendered | verify: human — the redaction tests pass in branch CI, including a secret placed in a step error and in a log excerpt
- [ ] dva tracker preview ci <run-id> renders title, body, labels and marker from a recorded failed receipt without network; preview validate and preview doctor render one item per problem, in text and --json | verify: human — the preview command tests pass in branch CI with no network listener
- [ ] tracker is a reserved command name and the generated references are current | verify: `/usr/bin/grep -q "\"tracker\": true" internal/config/reserved.go`
- [ ] USAGE.md documents the tracker block and dva tracker preview as implemented | verify: `/usr/bin/grep -q "dva tracker preview" USAGE.md`
