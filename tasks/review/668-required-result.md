---
id: TASK-668
title: "Resolve transferred obligations by original request ID"
type: feature
priority: P1
effort: L
exec-tier: strong
status: review
depends-on: ["667-required-coverage.md"]
created: 2026-12-30
---

## Summary

Required verification step 3 of 4. Verify bound successor receipts through chains for standard and named profiles. Preserve direct SHA evidence semantics.

## Completion Criteria

- [x] Verify bound successor receipts through chains for standard and named profiles. Preserve direct SHA evidence semantics. | verify: human — inspect queue regression cases and CI evidence

## Verification

TestRequiredOriginalID and TestRequiredNamedStandard in internal/cirun/queue_required_test.go. Verify the candidate in full CI before integration.
