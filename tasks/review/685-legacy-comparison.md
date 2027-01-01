---
id: TASK-685
title: "Prove legacy comparison and feature coverage before transfer"
type: feature
priority: P1
effort: M
exec-tier: strong
status: review
depends-on: []
created: 2026-12-30
---

## Summary

Compare historical full feature sets and cancelled attempts. For coverage, prove the base, changed Rust lines and floor obligations before replacing the original ID. Preserve pinned or unproven work.

## Completion Criteria

- [x] Verify every transferred ID follows the latest eligible candidate and report any remaining queue obligations. | verify: human — inspect queue evidence and retained requests

## Verification

On 2026-12-30 the ndea-rs queue was empty before intake. The old full request 2938921c used a different enterprise-cli feature set. The old coverage request 829ce5ad had no fixed base, no Rust delta from its parent and no floor change. Both and their later full and coverage candidates b29c300a and 65a43dc4 were already cancelled by the owner. No pending obligations could transfer. Historical d0da2782 and c85427e8 still resolve to unresolved because their successors were cancelled. The provenance key 6cfe8a81 resolves to a verified pass via e0b7962f.

After TASK-684 integrated fe0c0469, queue show confirmed that head for both new user requests. Full 20261230T090016Z-492d7017 checks the whole tree. Coverage 20261230T090018Z-2a5204c2 preserves base 45888948, including the change to crates/nd-scan/src/lib.rs. Both were pending and protected at intake with agent_queue_purpose_reference_missing warnings. The consolidation preview found no additional replacements for these requests. Registration supplies no pass evidence.

## Review Attempts

1. 2027-01-01: Independent read-only audit at `60a7e1dd`. Held, no verdict. Nothing could
   transfer, so "every transferred ID" was never exercised. The ndea-rs results could not be
   checked here.
