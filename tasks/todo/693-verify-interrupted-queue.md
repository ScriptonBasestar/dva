---
id: TASK-693
title: "Verify retry and coverage on the integrated candidate"
type: feature
priority: P1
exec-tier: strong
status: todo
created: 2026-12-30
---

## Summary

Check the installed coverage toolchain, rerun the failed coverage request and verify the original full retry without duplicate submissions.

## Evidence

- Candidate `fe0c0469b8de` has a pending full retry under `20261230T090016Z-492d7017`. The old receipt predates retry fingerprints.
- Coverage `20261230T090018Z-2a5204c2` failed without cargo-llvm-cov. With 0.9.0, llvm-tools and diff-cover 12.0.0 the project preflight passed.
- The host queue hook rejected the purpose-reference prefix for the new coverage submission. A new receipt and both final outcomes are still required.

## Completion Criteria

- [ ] Check host prerequisites, original queue keys and rerun results | verify: human — inspect regression evidence and queue receipts
