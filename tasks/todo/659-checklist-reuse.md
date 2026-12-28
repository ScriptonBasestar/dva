---
id: TASK-659
title: "Generalize checklist generation after a pilot and verify a second DevBox"
type: feature
priority: P2
effort: M
status: todo
created: 2026-12-29
---

## Summary

Start after the checklist-pilot-v1 handoff documents one real manual verification cycle and operator feedback. A missing summary means the prerequisite is still open. Use only sanitized evidence and synthetic fixtures.

Keep procedures, grouping, expected results and environment settings in each project. Check the DVA adoption criteria and roadmap before selecting a shared implementation. Preserve existing project interactions named checklist and their generate/open behavior.

## Completion Criteria

- [ ] Review the sanitized pilot summary and record reusable requirements, product fit and command compatibility before implementation. | verify: human — Inspect pilot evidence and adoption rationale
- [ ] Generate offline HTML from documented Markdown and project configuration without AI or private tools. Verify stable IDs, validation errors, progress, JSON resume, changed items, reports and failure drafts without automatic filing. | verify: human — Compare fixture inputs and offline outputs across revisions
- [ ] Run the same workflow in a second DevBox with different content and no renderer fork. Document both outcomes and hand off proven defaults for shared DevBox templates only after both runs succeed. | verify: human — Inspect two run summaries and template handoff
