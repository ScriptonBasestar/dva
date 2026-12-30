# Diagnose slow CI from receipts

Start with the user's feedback boundary, the required coverage and the owner of
each check. Use the project's target and warning thresholds. A target describes
the desired feedback time. The execution timeout limits a process. Keep them
separate. Do not change admission, deadlines or required checks to reach a target.

## Gather one baseline

Use existing receipts before requesting any new run. For example, for a 30 s
commit target and a 60 s warning threshold, inspect the same sample with both
thresholds. Check installed command help before using a new flag.

```sh
dva ci stats --profile commit --since 7d --limit 100 --target-duration 30s
dva ci stats --profile commit --since 7d --limit 100 --target-duration 60s
dva ci history --profile commit --since 7d --timing-summary --summary --max-rows 3
```

Agents get a bounded summary by default. Use `--llm --max-rows 3`
for a short ranking. Add `--fields duration_goal` to the stats queries above
for just the target, sample count and exceeded count. Prefer the default
summary when checking status counts too. Managed shells may reject commas. No external filter is required. Check
`dva ci stats --help` for supported fields. Use `--json --compact` only when
the full detail (for example step 3 below) is necessary.

1. Record the selected count, excluded samples and status counts. Separate
   failed, canceled and timed-out attempts, including requests that never ran.
   Check resource wait, execution, and elapsed time independently. Leave gaps
   unattributed without matching spans.
2. Use `native_stage_costs.ranking` to locate frequent or expensive children.
   Compare calls with runs. Repeated calls can have different inputs. An empty
   ranking requires checking collection and instrumentation first.
3. In the full stats output, within `observed_groups`, use `observed_stage_mixes` to find similar observed
   child names, multiplicities and worker budgets. Inspect the latest run and
   peak IDs with `dva ci show <id> --json`. Verify the exact selected inputs,
   revision, conditional steps, cache and host load separately. These groups
   describe observations. They cannot prove equal coverage or safe reuse.
4. Use `dva ci compare <before-id> <after-id>` for two matching runs. Inspect
   the dependency path and actual scheduler gaps. A parent already contains
   its children. Overlapping durations cannot be added to predict wall time.

## Design one change set

Trace expensive commands through wrappers. Identify the checks selected by
leaf edits, shared inputs, unknown paths and deletions. Check for obsolete
consumers, repeated dependency setup, checkout, parsing, compilation and
fixture creation. Keep shared and unknown consumers covered. Estimate the
critical path after the whole change set, avoiding double-counted savings.

Select before preparing expensive resources when the selector can run from a
small locked environment. Share only immutable inputs with matching identity.
Isolate mutable fixtures and join independent work within the admitted budget.
Keep failures and individual results observable. For opaque children follow the
native CI stage contract shipped with DVA. Emit bounded stage names and paired
events without commands, paths, arguments or secrets.

## Verify and report

Use the declared fast profile for the changed scope. Follow the host's gate and
queue policy for the final candidate. Record candidate and base, run IDs,
selected checks, elapsed and wait, the slowest remaining path, sample counts,
unverified cases and regressions. Report structural savings separately when
there are too few matching observations. Never turn a sparse sample into an
automatic policy change.
