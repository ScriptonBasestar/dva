# workflows/

Development workflows for **DVA itself** — multi-stage prompt sequences an AI agent
runs to improve DVA's skill, prompts, and tool. Distinct from product workflows and
from the skills, which have their own homes:

| Home | Purpose | Runs via |
| ---- | ------- | -------- |
| `workflows/` (here) | **Improve DVA itself** — dogfood loops that audit/improve the skill, prompts, and CLI while applying DVA to a real project | agent reads the numbered stage prompts |
| `agent-mesh-flows/` | **Product** — analyze/improve/diagnose a *user's* `dva.yml` | `am run dva-discover \| dva-improve \| dva-diagnose` |
| `skills/` | The canonical DVA **skills** (single source, projected to platforms) | loaded by the AI host; see `skills/README.md` |

> **`workflows/` vs `agent-mesh-flows/` are two layers, not competing paradigms** —
> an interactive orchestration loop (here) vs a deterministic `am`-run execution
> primitive. They are intentionally **not** wired together (dogfood exercises the
> skill/CLI directly). See `ARCHITECTURE.md` → "AI 워크플로우 층위".

## DVA dogfood

Start with [the workflow guide](dva-dogfood/README.md) for the required inputs.
For a new run, give the agent [the start prompt](dva-dogfood/00-start.md).
For a resumed run, use the recorded run directory and follow the next stage
identified by the workflow. Keep the prompts and their reference files together.

## Ownership and external links

This repository owns the DVA workflow and its stage prompts. The agent needs
access to this repository and the project being evaluated. The Markdown prompts
run without an external workflow gateway or a host-specific conversion step.

Other repositories should link to the
[public workflow directory](https://github.com/ScriptonBasestar/dva/tree/master/workflows/dva-dogfood)
so their readers can reach the maintained instructions without a local checkout path.
