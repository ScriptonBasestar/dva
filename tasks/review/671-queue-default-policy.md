---
id: TASK-671
title: "Default eligible required and optional checks to latest-pending"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
created: 2026-12-30
---

## Summary

Queue defaults step 1 of 3. Without queue settings, default local required and optional checks to latest-pending with or without a head. Preserve all, user, release, legacy and unsafe inputs.

## Completion Criteria

- [x] Without queue settings, default local required and optional checks to latest-pending with or without a head. Preserve all, user, release, legacy and unsafe inputs. | verify: human — inspect queue default regressions and CI evidence

## Verification

TestQueueDefaultPolicy in internal/cirun. Verify in CI before integration.

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. No case shows
   unsafe inputs kept under the default settings, and the card does not define the term.
