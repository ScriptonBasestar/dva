---
id: TASK-647
title: "tracker: config schema, validation, fingerprint and offline preview"
type: feature
priority: P2
effort: M
exec-tier: standard
status: done
created: 2026-12-07
quality-review: pass
quality-reviewed-at: 2027-01-02
quality-review-evidence: "Independent review PASS, integrated on develop 423e7cad. Full develop CI passed in GitHub Actions run 53155188061 (423e7cad)."
---

## Summary

Slice (a) of the issue-tracker integration designed in
[docs/76-issue-tracker-design.md](../../docs/76-issue-tracker-design.md). Adds the
`tracker` block to dva.yml and everything that can be built and checked without a
network: schema, validation, fingerprint, marker, redaction and payload rendering,
and `dva tracker preview`. Nothing is sent in this slice.

Contract owners: [config and dedupe](../../docs/76-issue-tracker-config.md) for the
schema, validation rules, fingerprint, normalisation and body;
[text processing contract](../../docs/76-issue-tracker-redaction.md) for the
allowlisted fields, the fail-closed excerpt path and the invariants I1–I4;
[field formats](../../docs/76-issue-tracker-fields.md) for each field's format and
the `schema:<path>` notation; the design doc's "보안과 개인정보" section for size
caps. This card owns the redaction **details** and the coverage of the defence-in-depth
layer through the test corpus and property and fuzz tests in its completion
criteria; the implementation review checks them against I1–I4.

Scope:

- `internal/config`: `TrackerConfig` structs, `schema.json` entries, merge rule
  (`provider` is structural, an override that changes it is a hard error), and the
  validation rules listed in the config doc. This card owns the schema and
  validation of **every** provider block in the config doc's "provider 블록"
  table (github, gitlab, jira, command); TASK-648, TASK-649 and TASK-653 add the
  adapters only. Validation reads no network and no environment values.
- New package `internal/tracker`: payload rendering from the contract's
  allowlisted fields only (title, body, comment and the stdin request), with
  each value format-checked; the fail-closed excerpt path (redaction over the
  whole text before any cut, per line for multi-line values; exact-value
  replacement of known paths; masking before path rewriting; then the separate
  remaining-secret check that replaces the whole excerpt with
  `excerpt withheld`); the defence-in-depth masking (encoded variants,
  patterns); normalisation of the signature only, fingerprint (`v1-` + 24 hex),
  marker and label; size caps with a visible truncation note. Excerpts are
  redacted and path-rewritten but not normalised. Tokenisation and the
  best-effort `<abs>/<last element>` rewrite are implementation details fixed
  by the corpus below.
- Corpus: `internal/tracker/testdata/redaction/` holds one named case per
  corpus entry in the completion criteria, each with the raw input, the known
  secrets and paths of the simulated machine, and the expected outbound text.
  A property test and a fuzz target cover the excerpt path. A defect found later
  is added as a new case before it is fixed.
- `preview ci <run-id>` builds the redaction value list from the current config
  and environment and says so on its first line ("redaction uses current values").
- `internal/config/reserved.go`: reserve `tracker`; run `make generate`.
- `internal/cli`: `dva tracker preview ci <run-id>` (renders from a recorded failed
  receipt, offline) and `dva tracker preview validate|doctor` (renders from the
  current results). Text and `--json`.

Out of scope: adapters, sending, `--report` flags (slices b, d, e).

Grades: implementation standard; independent review strong (redaction and
fingerprint stability are the security-relevant parts).

## Implementation Notes

Implemented on 2027-01-01. The checked criteria are the ones whose `verify:` command
was run. The tests behind the unchecked criteria are written and compile under
`go vet`, but **they had not been run** at that time, and neither had the fuzz target. The corpus
expectations were traced by hand, so a first run may show a wrong expectation as well
as a wrong implementation. The strong independent review is outstanding.

## Completion Criteria

- [x] The schema declares the tracker block of docs/76-issue-tracker-config.md | verify: `/usr/bin/grep -q "\"tracker\"" internal/config/schema.json`
- [x] The schema declares the jira deployment values | verify: `/usr/bin/grep -q "data_center" internal/config/schema.json`
- [x] dva validate rejects each invalid case the config doc lists (missing project_key, project_key outside its format, a label breaking the common label rule, an unknown command placeholder, unknown provider, extra provider block, missing or unknown provider field for each of github, gitlab, jira and command, jira deployment outside cloud or data_center, email_env present or absent against deployment, timeout outside 1s to 60s, bad env-var name, token value key, plain http without insecure_http, empty or undeclared ci_failure profiles, out-of-range limits, reopen without a command reopen op or a jira reopen_transition, comment policy without a command comment op, a string in place of a boolean for enabled, include_message, include_warnings or insecure_http, an unknown key at any depth of the block, both also when they come from a module or override) without network or env-value reads | verify: human — the tracker validation tests, one per listed case, pass in branch CI
- [x] A module or override that changes tracker.provider is a hard merge error; other tracker keys deep-merge like other map sections | verify: human — the tracker merge tests pass in branch CI
- [x] The fingerprint is v1- plus 24 hex over the documented fields with the documented normalisation order | verify: `/usr/bin/grep -rq "func Fingerprint" internal/tracker`
- [x] The same failure seen from two checkout paths, two HOME directories, two GOMODCACHE or temp locations (including a /private/var/folders spelling of TMPDIR), or with different numbers and hex ids, yields one fingerprint, and no username appears in the signature | verify: human — the fingerprint stability tests pass in branch CI
- [x] The redaction corpus directory exists with one case per entry below | verify: `/usr/bin/find internal/tracker/testdata/redaction -type f -print -quit`
- [x] I1 allowlist: for ci, validate and doctor items, the rendered stdin request has exactly the protocol keys of the adapters doc, and every title, body and comment line is an allowlisted field of the redaction doc, the marker, or an excerpt block; with include_message false and log_excerpt.max_lines 0, a step error, validate message, doctor finding and run log that each hold a known secret contribute no byte to the payload, and a field value failing its format check, or a scope or subject holding a known secret, is left empty; a schema path outside the documented notation becomes `schema:(other)` | verify: human — the payload allowlist tests pass in branch CI
- [x] I1 fail closed (masking disabled in the test, so the remaining-secret check acts alone): an excerpt containing a base64-shifted secret (trimmed shift 1 inside `base64(user:password)`) is withheld; a double-base64 secret and a base64-of-percent-encoded secret, neither a masking variant, are withheld; a withheld excerpt is replaced whole by `excerpt withheld` and no line of it appears in the payload; a check that cannot finish also withholds | verify: human — the excerpt fail-closed tests pass in branch CI
- [x] I1 property and fuzz: a property test over generated secrets of 8 or more bytes, the defence-in-depth encodings and surrounding text, and a fuzz target over the excerpt path, assert that every outbound excerpt is either `excerpt withheld` or passes the remaining-secret check | verify: human — the property test and the fuzz seed corpus pass in branch CI
- [x] Corpus defence in depth (masking keeps the excerpt): a base64 secret containing `/`; a webhook-URL secret inside a Go dial error (`Post "https://hooks.example/services/T0/B0/XXXX": dial tcp …`); a secret overlapping the config root; a multi-line PEM secret under a `*KEY*` variable, rendered whole and with a tail cut and a size cap that land inside it; a secret of 8 or more bytes made of digits or hex (masked, not normalised to <n> or <hex>); a sops `DB_PASSWORD` containing `"`, `\` and `&` rendered through Go `%q` (a net/url `parse "postgres://app:…@db/app"` error), through Go's JSON encoder (with `\u0026` for `&`), and percent-encoded in a URL query and in userinfo; the same secret printed as standard and URL-safe base64; a `PASSWORD` whose length is not a multiple of 3 inside `base64(user + ":" + password)` (`curl -u` Basic auth, Docker `auth`) with `user:` prefix lengths of 0, 1 and 2 mod 3, caught by the trimmed shift 0, 1 and 2 variants respectively; a secret followed by data with a prefix of 0 mod 3 and a secret length not a multiple of 3 (`base64(token + ":x-oauth-basic")` from `curl -u "$GITHUB_TOKEN:x-oauth-basic"`), caught only by the trimmed shift 0 variant. Each case renders the excerpt masked, not withheld; the output passes the remaining-secret check and has no `<abs>/` inside a masked span | verify: human — the defence-in-depth corpus cases pass in branch CI and the strong implementation review confirms each case asserts its expected output
- [x] Corpus I2 (known paths): a `file:///` URI under home (Kotlin/Gradle `e: file:///…`); `-L/home/x/lib`; `PATH=/usr/bin:/home/x/bin`; a Windows path `C:\Users\John Smith\…` with home from os.UserHomeDir; a /private/var/folders spelling of TMPDIR; as defence-in-depth cases, the Windows path's Go `%q`-escaped form and its file URI `file:///C:/Users/John%20Smith/…`. Each raw-byte case is rewritten and contains no known path and no username element; with encoded-path rewriting disabled in the test, the remaining-secret check withholds each defence-in-depth case whole; an unknown absolute path ending in the username (`/srv/<user>`, rewritten to `<abs>/<user>`) is withheld; a known path that occurs only as the prefix of a different path (TMPDIR `/tmp` in `/tmpfoo`) is not rewritten to `<tmp>` and does not withhold the excerpt, and the different path is rewritten as an unknown absolute path (`<abs>/tmpfoo`); a username equal to a common element (home `/home/dev`, text `/dev/null`) withholds the excerpt; `[redacted]` and placeholders are never rewritten | verify: human — the corpus I2 cases pass in branch CI and the strong implementation review confirms each case asserts I2
- [x] Corpus encodings outside the masking list: the Windows home path `C:\Users\John Smith\…` in JSON-escaped form (`C:\\Users\\John Smith\\…` inside a JSON string) is rewritten to `<home>`, and with encoded-path rewriting disabled in the test the remaining-secret check withholds it whole; a known secret under three nested encodings (base64 of percent-encoding of base64), one layer deeper than the check decodes; a known secret printed as hex (lower and upper case) and as base32 (with and without padding), neither a masking variant nor decoded by the check. Each three-layer, hex and base32 case asserts its exact outbound text, so the non-guarantee of I4 is a recorded outcome and any later change to it is a visible corpus diff | verify: human — the encoded-form corpus cases pass in branch CI and the strong implementation review confirms each case asserts its expected output against the redaction doc
- [x] Corpus cut boundary and false positives: a known secret spanning the 512-byte message excerpt cut is masked before the cut and no substring of it of 8 or more bytes appears in the excerpt; a base64-heavy log tail (data URIs, checksums, base64-encoded artifacts) holding no known secret, known path or username element in any decoded span is sent unchanged, not withheld, and the check finishes on it | verify: human — the cut-boundary and false-positive corpus cases pass in branch CI and the strong implementation review confirms each case asserts its expected output
- [x] Corpus negatives and stability: a non-secret short env_file value (DEBUG=1) and an APP_NAME contained in the root path are not redacted; a secret under 8 bytes is not redacted, does not withhold an excerpt, and is warned about; URL userinfo, query values, bearer tokens, `Authorization: Basic <token>` headers, private key blocks and password= forms are masked by patterns; no hostname is rendered; the same failure on two simulated machines (different root, home, GOMODCACHE, temp dir and secret values) yields identical outbound text and one fingerprint | verify: human — the corpus negative and two-machine cases pass in branch CI
- [x] dva tracker preview ci <run-id> renders title, body, labels and marker from a recorded failed receipt without network; preview validate and preview doctor render one item per problem, in text and --json | verify: human — the preview command tests pass in branch CI with no network listener
- [x] tracker is a reserved command name and the generated references are current | verify: `/usr/bin/grep -Eq "\"tracker\":[[:space:]]*true" internal/config/reserved.go`
- [x] USAGE.md documents the tracker block and dva tracker preview as implemented | verify: `/usr/bin/grep -q "dva tracker preview" USAGE.md`

## Review Attempts

1. 2027-01-01: Independent read-only audit against develop `e94954b5`, whose full CI run passed
   every unit shard. Checked the criteria whose every clause has a test. Open: no-network and
   no-env-read validation; valid module deep-merge; validate and doctor titles and exact stdin
   keys; `:x-oauth-basic`, digit-only and hex-only secrets in signatures; `DEBUG=1`/`APP_NAME`
   classification; hostname absence; preview from a real failed receipt. The implementation
   review named in the `verify` text is also outstanding. The `/tmpfoo` criterion disagrees
   with the corpus, which expects `<abs>/tmpfoo`; someone must decide which is right.
2. 2027-01-01: The user accepted changing the `/tmpfoo` criterion to what the corpus and the
   redaction doc say: `/tmpfoo` becomes `<abs>/tmpfoo`.
3. 2027-01-02: Every clause left open by attempt 1 now has a test: `tracker_gaps_test.go` (config),
   `allowlist_gaps_test.go` and two new corpus cases (tracker), and
   `tracker_preview_gaps_test.go` (preview of a real failed receipt and of validate and doctor).
   The implementation review compared every corpus case with the redaction doc and passed it.
   Preview renders one item per distinct problem: problems with equal fingerprints share one. Full develop CI passed in
   GitHub Actions run 53155188061 (`423e7cad`).
