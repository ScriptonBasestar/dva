# AGENTS.md — DVA (Dev Virtual Auto)

이 문서는 에이전트가 DVA 저장소를 탐색하고 변경할 때 필요한 작업 규칙과 코드 지도를 제공한다.

## Overview

DVA는 개발 환경 구성을 일관되게 선언하고, 암호화된 설정과 함께 가상환경부터
네이티브까지 실행·테스트하는 도구입니다. 새 기능의 채택은 먼저
[SOUL.yaml의 기능 채택 기준](SOUL.yaml)과 [제품 범위](PRODUCT.md#product-boundaries)에
대조합니다. 아래 저장소 운영 규칙은 제품 기능이나 제품 목표를 정의하지 않습니다.

- `stack` = 재사용 가능한 실행 대상 선언
- `plans` = 실제 실행 가능한 이름
- `environments` = `dev/stg/prd` 같은 환경 차이
- `sites` = `local/office/remote/cloud` 같은 실행 host 차이
- `env_file` = 공통 로컬/비밀값 입력
- `interactions` = 단발성 편의 명령
- `provision` = 준비/초기화 절차

## Documentation Ownership

문서 작업에서는 목적에 따라 다음 순서로 읽습니다.

| Need | Loading Order |
|------|---------------|
| 제품 판단 | `SOUL.yaml` → `PRODUCT.md` |
| 아키텍처·구현 | `SOUL.yaml` → `PRODUCT.md` → `ARCHITECTURE.md` |
| 사용법 | `README.md` → `USAGE.md` |
| 릴리스·작업 계획 | `PRODUCT.md` → `ROADMAP.md` → `tasks/README.md` |
| 코드 작업 | `AGENTS.md` → `ARCHITECTURE.md` → 해당 소스 |
| 설계 문서 탐색 | `docs/README.md` → 해당 문서 |

각 사실은 하나의 canonical document만 소유합니다.

- `docs/README.md`: 설계 문서 분류와 읽는 순서
- `SOUL.yaml`: Why, 핵심 신념, 변하지 않는 tradeoff
- `PRODUCT.md`: What/Who, 사용자 가치, 제품 경계와 현재 상태
- `ARCHITECTURE.md`: How, 컴포넌트 책임, 의존 방향, 데이터 흐름
- `README.md`/`USAGE.md`: 설치, 시작, 사용자 레퍼런스
- `ROADMAP.md`: 다음 릴리스 목표와 인수 기준 (미공개 변경 목록은 `CHANGELOG.md`)
- `AGENTS.md`/`CLAUDE.md`: 에이전트 명령, 금지사항, repository navigation
- `tasks/README.md`: 작업 보드, 실행 카드와 검증 증거의 진입점

다른 문서에는 한두 문장 요약과 상대 링크만 둡니다. 같은 목록, 표, 다이어그램을
복사하지 않습니다. 미래 후보는 `ROADMAP.md`가 채택해 실행 카드로 전환하기 전까지
현재 지원 기능처럼 서술하지 않습니다.

## Task completion review

카드를 `done`으로 옮기기 전에는 구현 세션과 다른 세션에서 `done-review`를 거쳐야 한다.
카드 frontmatter에는 `quality-review: pass`, `conditional`, `waived` 중 하나를 남기며,
`waived`에는 `quality-review-evidence`도 남긴다. 전이와 증거의 정확한 규칙은
catalog ID `ce-agent-kit`의 `src/units/task/skills/quality-review/prompt.md`와
`docs/10-ce-cli/18-task-archive.md`의 리뷰·증거 계약을 따른다. 위치는 portfolio
resolver로 찾고 실행에는 active runtime의 설치된 task quality-review 기능을 사용한다.
workbook 내부 파일은 필수 의존성으로 삼지 않는다. 이 저장소의 완료 규칙과 증거 경로는
여기서 소유하며, 외부 계약 참조가 다른 저장소의 변경 권한을 뜻하지 않는다.

`blocks:`를 선언한 done 카드는 여기에 더해 `quality-review-receipt`를 남긴다 —
`ce task validate`가 그 파일을 읽어 `reviewed-card-sha256`을 카드의 정본 digest와
대조한다. 경로는 `tasks/done/evidence/<TASK-ID>/done-review-<sha>.json`이며 Git이 추적한다.
`tmp/` 아래에 두면 그것을 만든 체크아웃에서만 유효해 카드의 판정이 재현되지 않는다
(TASK-388). 규칙과 근거는 `tasks/done/evidence/README.md`.
봉인된 done 카드의 사실관계 정정은 위조(리뷰 없이 digest 갱신)가 아니라
[docs/406-sealed-card-correction.md](docs/406-sealed-card-correction.md)다.

## Optional completion capture

Host-adopted contribution capture runs after successful source delivery under the
destination's explicit policy. Follow [completion evidence capture](docs/evidence-capture.md).
No destination is hardcoded here; installation or a catalog relationship alone is not adoption.

## Repository Map

구현 경계와 데이터 흐름의 원본은 `ARCHITECTURE.md`입니다. 아래 목록은 코드 탐색용입니다.

```text
cmd/dva/main.go                → Entry point
internal/cli/                  → Cobra commands
  root.go                      → Dynamic routing (interaction → run)
  compose.go                   → up/down/stop/restart verbs (plan and whole-stack paths)
  run.go, list.go, show.go     → Core commands
  plan_lifecycle.go            → Plan verb execution path (resolved plan → orchestrator)
  plan_runtime.go              → planRuntime: imported plan ↔ owning child config (TASK-262)
  command_runtime.go           → commandRuntime: interaction/provision owner resolution (TASK-264)
  validate.go                  → dva config validate (schema + semantic warnings)
  config_migrate.go            → dva config migrate (legacy declaration conversion)
internal/config/               → dva.yml loading, env interpolation, schema validation
  config.go                    → Config struct (Stack, Plans, Environments, Sites, Interaction, etc.)
  lifecycle.go                 → LifecycleEntry, plugin config types (Compose, Kubectl, Helm, ...)
  lifecycle_helpers.go         → SortedStack(), PrimaryComposeEntry(), ComposeEntries(), etc.
  merge.go                     → Field-level deep merge (modules/override 적용)
  validate_warnings.go         → semantic warning checks + canonical order (non-fatal; `ValidateWarnings()` is the list)
  reserved.go                  → Reserved/restricted field definitions
internal/lifecycle/            → Execution plan resolution + runtime orchestration
  orchestrator.go              → Resolved entry execution and teardown
  process.go                   → Process execution and signal handling
internal/runner/               → Interaction execution (DockerCompose, Kubectl, Local)
internal/exec/                 → Process execution (syscall.Exec, subprocess)
internal/skillinstall/         → dva skill install|status|uninstall|backup (no AI runtime needed)
internal/skillclaim/           → Agent Skills claim protocol (installed-file ownership verdicts)
tools/                         → doccheck, flowcheck, skillgen (make doc-check / make generate)
tasks/done/evidence/                → Git-tracked review receipts (ce task validate reads these)
```

## Key Flows

아래 흐름은 코드 탐색을 위한 요약이며, 시스템 경계의 원본은 `ARCHITECTURE.md`다.

### Plan Lifecycle (`dva up/down/stop/status <name>`)

1. CLI는 실행 이름을 받음. 예: `local-dev`, `backend/local-dev`
2. Resolver가 `plans`, `environments`, `sites`, `env_file`, 전역 `vars`를 결합해 immutable `ExecutionPlan` 생성
3. plan의 `entries`가 `stack` 선언을 참조
4. 각 resolved entry는 `default_runner`, site override, plan override를 거쳐 최종 runner를 결정
5. `depends_on` + `order`로 wave 계산
6. runtime은 계산된 순서대로 Up/Down/Stop 실행
7. Down은 역순 teardown (LIFO)

### Interaction Execution (`dva run ...`)

1. `cli/root.go`: Built-in command가 아니면서 `interaction`에 있으면 `run`으로 라우팅
2. `cli/run.go`: `InteractionTree`로 명령 resolve
3. subproject import인 경우 canonical name (`backend/shell`) resolve
4. `cli/command_runtime.go`가 owner 해석 — 실행 소유권은 선언한 child effective config에
   있음 (child `vars`/`environment`/`env_file` 적용, child config directory 기준, parent
   같은 이름 값 미혼입 — TASK-264)
5. `runner/runner.go`가 `DockerComposeRunner`, `KubectlRunner`, `LocalRunner` 중 선택

### Provision Execution (`dva provision ...`)

1. provision은 준비/초기화 절차를 담당
2. subproject import인 경우 canonical name (`backend/setup`) resolve
3. import된 profile 역시 child effective config가 실행을 소유 — `cli/command_runtime.go`의
   owner 해석 후 child 환경과 config directory로 step 실행 (TASK-264)

### Config Loading

1. Walk up from CWD to find `dva.yml` (or use `$DVA_FILE`)
2. Merge `.sb/dva/*.yml` modules
3. Merge `dva.override.yml`
4. Validate against embedded `schema.json`
5. Resolve stack declarations, plans, environments, sites, subprojects

### Stack Declaration Principle

```yaml
stack:
  core-compose:
    default_runner: compose
    runners:
      compose:
        files: [docker-compose.yml, docker-compose.dev.yml]

plans:
  local-dev:
    environment: dev
    site: local
    entries:
      - name: core-compose
        runner: compose
        services: [postgres, redis]
```

원칙:

- `stack`은 선언 저장소
- `stack` 엔트리는 multi-runner logical unit이 될 수 있음
- compose의 부분 서비스 선택은 `plans.entries[].services` 에서 수행
- 최종 runner는 선언된 runner 중에서만 선택 가능
- 실행 순서는 `plans.entries[].order` 와 `depends_on` 에서 결정

### Config Merge (modules/override 적용)

1. `config/merge.go`: `mergeFrom()` — base config에 overlay 적용
2. Map 섹션 (stack, plans, environments, sites, interaction 등): key별 deep merge
3. List/Scalar: replace (나중 레이어 우선)
4. 구조적 필드 (`plugin`, `runner`): override 시 hard error
5. 상세 규칙은 `docs/30-config-merge-semantics.md` 와 새 구조 문서들에 정리

## File Map

| Task | Files |
|------|-------|
| Add new CLI command | `internal/cli/` + register in `root.go` init() |
| Change reserved built-in commands | `internal/config/reserved.go`; run `make generate` and `make check-generate` before committing the generated references |
| Add new stack plugin | `internal/config/lifecycle.go` (config type) + `internal/lifecycle/` (executor) |
| Add new runner | `internal/runner/` + update `NewRunner()` factory |
| Modify config schema | `internal/config/schema.json` + `config.go` structs |
| Add/modify plan resolution | `docs/31-execution-plan-resolution.md` + `internal/lifecycle/` resolver/orchestrator |
| Fix env interpolation | `internal/config/environment.go` |
| Modify compose behavior | `internal/runner/docker_compose.go` |
| Plan orchestration | `internal/lifecycle/orchestrator.go` |
| Legacy declaration migration (`dva config migrate`) | `internal/config/migrate*.go` + `internal/cli/config_migrate.go` |
| Config merge logic | `internal/config/merge.go` |
| Validation warnings | `internal/config/validate_warnings.go` |
| Stack declaration inspection | `internal/cli/show.go` (`dva show` lists every entry) |

## Build & Test

검사 전에 [장비 공용 큐](docs/ci-queue.md)에서 직접 실행과 예약의 차이, 기존 실행 합류 조건을 확인한다.
대기 중에는 중복 실행하지 않는다. 대체된 후보와 예약 등록은 통과 증거가 아니다.

이벤트별 T1·T2와 `commit/core/full` 선택은 [commit 파일럿](docs/ci-commit-pilot.md)을 따른다.
`make ci`는 staged fast 검사이며 이전 전체 core 범위는 `make ci-core`에 보존한다.

DVA 자체의 복구·독립성 검증에서는 native 도구 직접 실행을 허용한다.
`make recovery-check`(long run: agents do not run; idle/CI/user only)로 설치된 DVA CLI 없이 빌드와 핵심 검사를 검증한다.
이 저장소의 복구 작업에서는 스킬의 DVA 우선 실행 규칙보다 이 예외를 우선한다.
정본 절차와 보장 범위는 [CI 복구 경로](docs/53-ci-profiles.md#dva-자체-개발의-복구-경로)를 따른다.

```bash
make build      # → ./bin/dva
make test       # go test -race -cover ./...
make doc-check  # 7 gates: doccheck, cilabels, flowcheck, planprogress, yamlcheck, changelogcheck, ciparity (Makefile `doc-check` target is canonical)
```

공개 릴리스 운영 순서는 [수동 공개 릴리스 런북](docs/52-manual-release-runbook.md)을 따릅니다.

## Documentation gate (TASK-090 option B)

Limits (LLM-friendly linear reads):

- **Size:** ≤500 lines and ≤10240 bytes — enforced only under `docs/` and `workflows/`
- **Links:** relative file targets and heading anchors — checked on **all** inventory Markdown (not only docs/workflows)
- **Command:** `make doc-check` → `go run ./tools/doccheck`

Size exemptions (lookup / contract documents — splitting harms the use case; links are still checked):

| Path | Reason |
|------|--------|
| `USAGE.md` | User-facing manual kept as one document by design |
| `skills/*/references/` | Lookup tables; skillgen rewrites reference links |
| `agent-mesh-flows/shared/library/` | Lookup tables / schema corpus |

The checker inventories **tracked files that still exist in the worktree + non-ignored untracked** files (tracked deletions are excluded so mid-move index blobs cannot mask broken links; ignored `tmp/` cannot make a miss look valid), skips git symlink aliases (mode `120000`) and checks the canonical target once, and fails on zero candidates/links, any broken relative link/anchor in repository Markdown, or oversized docs under the size-enforced paths.

**Task links survive state transitions (TASK-143).** A task's identity is its number (`NNN-slug.md`); its directory is its state (`todo`/`done`/`archive`/…), which changes when it is worked or archived. The checker resolves a `tasks/<state>/NNN-…` markdown link — and the same path written inside inline code (where `verify:` bindings live, invisible to the link scan) — to whichever state directory actually holds `NNN-…`. One match resolves the reference; zero is a genuine broken link; more than one is an ambiguity the gate refuses to guess. So archiving a task no longer breaks inbound links: `make doc-check` stays green across a move without a repoint pass.

**Verify bindings must not depend on agent shell wrappers (TASK-221).** On a task criterion
line, doccheck reads the first inline-code span after `verify:` after removing fenced examples;
later spans are annotations. Human-only checks use unquoted `verify: human — …`; a backticked
`human —` span is mechanical like any other inline binding. Mechanical bindings invoke `grep` and `find` through the
POSIX `command` builtin (`command grep`, `command find`; `command -p grep` also passes), which
bypasses shell functions and aliases and still searches `PATH`, so the recorded corpus and
ordering are reproducible in an ordinary shell on any host, including those without
`/usr/bin` tools. An absolute path (`/usr/bin/grep`) still passes for existing cards;
`command -v grep` is a lookup, not an invocation. `wrapped_tool_bindings` reports the declared
population and `bare_tool_bindings` must remain zero.

**The validator's volatile-zone suggestion needs one edit before it passes here (ISSUE-011).**
`ce task validate` rejects a binding that names a card by its state directory and suggests a
replacement of the form ``find tasks -name '…'`` or ``grep -rq --include='…' … tasks``. Taken
literally that suggestion fails the rule above, because both tools are named bare. Prefix them
(`command find`, `command grep`) and both gates pass. The two checks are each correct and a
form satisfying both exists; only the advice is one edit short, so write the prefixed form
directly instead of discovering it at the second gate.

**ISSUE-013 was fixed upstream, but an installed `ce` may predate the fix.** Commit
`8f2ed451` makes current CE source write frontmatter `status:` during `move`, `resolve`,
and `archive`. This workstation's installed binary may lag that source: an older binary
can move a card and sync a body `**Status**` cell without updating frontmatter, and the
board validator may still report READY. After `ce task move`, verify the frontmatter
matches the destination; correct it manually only if stale, then run `make doc-check`
before committing a zone change. This keeps the 2026-09-14 ISSUE-013 observation useful
for older installed versions without describing it as current source behavior.

## Flow decision-path gate (flowcheck)

`make doc-check` includes the same checks as `go run ./tools/flowcheck` for flows under
`agent-mesh-flows/` and fails the build on **16 rules**. Each one exists because am fails
*silently* in that case — an inert `when:` gate, a comment that blocks the command below it,
a probe that quietly stops matching — so `am validate` reports the flow valid while the run
produces a confident wrong answer.

Rule ids, the am behaviour behind each, and a wrong/right example:
[docs/51-flowcheck-rules.md](docs/51-flowcheck-rules.md). The id list there is derived from
the source string literals, not hand-kept — that document carries the extraction command.

## Source file length is not gated here (TASK-219 ruling)

**dva declares no limit on Go source file length, and nothing in this repository
enforces one.** `make lint` (`Makefile:44`) is four gates, not one: `go vet ./...`,
`gofmt -l` through `fmt-check`, `golangci-lint run ./...`, and `gopls check
-severity=hint` over `cmd internal tools`. CI runs the same four as separate steps —
Vet (`.github/workflows/ci.yml:34`), Format (`:48`), `golangci-lint-action@v8` (`:53`),
gopls check (`:72`). `.golangci.yml` enables the default set plus `modernize` and
`unparam`, and sets `govet: enable-all: true` with exactly two analyzers disabled by
name (`fieldalignment`, `shadow`). Not one of the four measures file length, and the two
golangci-lint linters that would — `funlen`, `lll` — are not enabled:

```bash
git grep -cE 'error_lines|max-lines|funlen|lll' -- Makefile .golangci.yml
# no output, exit 1
```

`make doc-check` does gate size, but only Markdown, and only under `docs/` and
`workflows/` (see the documentation gate above) — this file is under neither. That
contrast is the whole point: docs have a declared, versioned, CI-enforced limit; source
has none.

**A workstation may still gate it, and its verdict is advisory here.** ce-agent-kit
ships a `PostToolUse` hook (`ce-validate-filesize.sh` → `ce validate filesize`) whose
`file-size.yaml` sets `go` to `warning_lines: 300` / `error_lines: 500` and `test` to
`400` / `600`. A contributor cloning this repository does not have it. Do not cite it in
a commit message or a review as "the limit" without saying whose it is (TASK-211), and
do not cite the cache path without a date — it is versioned and moves.

"Advisory" describes its status here, not its track record: `tasks/_archive/2026-09/187-…` and
`tasks/_archive/2026-09/193-…` each split a Go file specifically to stay under 500, neither citing
a repository rule because there is none to cite. Splitting a file for that reason is a
legitimate choice; making it as though the repository required it is not.

**An error-shaped file length verdict does not mean your edit was rejected.** The hook
runs *after* the write has already landed — exit 2 is feedback, not a failed tool call.
What a retry costs depends on the shape of the edit, which is why "it is only a retry"
is not a safe default: a `Write` re-lands the same bytes harmlessly, an `Edit` whose
`old_string` the first pass consumed fails loudly, and an `Edit` that wrapped or
extended a still-present `old_string` matches again and lands the addition twice. Read
the verdict, then continue.

**A fourth option exists and is deliberately not taken.** `file-size.yaml` carries an
`exemption:` block matched on the bare token `size-limit: exempt`, so `// size-limit:
exempt` in the first 1KB of a Go file suppresses the verdict for that file entirely
(`<!-- size-limit: 2000 -->` sets a custom budget instead). That would end the
misreading by deleting the message — and with it the only signal anyone gets that a file
is growing, on precisely the thirteen files where the signal is worth most. The ruling
keeps the message and corrects what it means.

**The verdict names whichever file you touched, never the census.** Measured at
`3ad895a` over `git ls-files '*.go'` (289 files, not a sample): **13 of 117 non-test
files exceed 500 lines** — largest `internal/config/config.go` at 1162 and
`internal/cli/compose.go` at 1142 — and **4 of 172 `_test.go` files exceed 600**. So a
file being over the limit is the normal case in this repository, not an anomaly of the
file you happened to edit.

```bash
for f in $(git ls-files '*.go' | grep -v '_test.go'); do
  n=$(wc -l < "$f"); [ "$n" -gt 500 ] && printf '%5d  %s\n' "$n" "$f"
done | sort -rn
```

**No source file is split on the strength of that verdict alone.** Splitting one of the
thirteen is its own task, argued on its own merits and filed as its own card. If the
ruling is ever revisited to declare a limit here, it needs a starting threshold above
the current worst file or a grandfathered list, because CI would otherwise go red on
thirteen files on day one.

## Parallel-safe card-ID allocation (worktree isolation)

Card IDs are picked locally, per worktree, with no shared coordination service —
follow the git-workflow worktree isolation pattern, then let detection catch what
isolation cannot prevent:

- Worktree directory naming: `~/worktrees/<product>/<repo>/<actor>__<host>__<type>__<slug>`
  (e.g., `~/worktrees/misc/dva/opencode__mbp__feat__task-405`)
- Each worktree claims card IDs only from IDs visible in its own isolated worktree
- New card ID = max(id seen in current worktree) + 1, **never** guess across worktrees.
  This picks a good id in the common case, but it is **not** collision-proof: two
  worktrees cut from the same board snapshot compute the same max and can mint the
  same id — worktree isolation does not stop this, because both sides are isolated
  from each other in exactly the same way at exactly the same moment.
- Before creating a new task card, run `make doc-check` to verify no duplicate IDs
- `tools/doccheck/cardids.go::func checkDuplicateCardIDs` scans `tasks/` directories
  and reports duplicates — exit code 0 = IDs are unique across all state directories.
  This detector, run after the fact, is the actual guard against a collision, not the
  `max+1` rule above; treat any `DUP-ID` finding as expected fallout of parallel
  allocation, to be resolved via the linked correction procedure, not as a process failure.
- If `make doc-check` reports `DUP-ID`, follow
  [docs/407-correction-procedure.md](docs/407-correction-procedure.md) to select the
  renamable card and sweep its old-ID references instead of introducing a new
  allocation scheme.

This rule is enforced by `make doc-check` (TASK-090) and `ce task validate` (TASK-221),
which both use `/usr/bin/grep` and `/usr/bin/find` with absolute paths so the recorded
corpus and ordering are reproducible in an ordinary shell. A card can therefore sit in
`tasks/done/` with an old ID value — neither `ce task validate --all` nor `ce task gate`
objects: both report the board READY — but `make doc-check` catches the conflict as
`DUP-ID  <path>: zone tasks/<zone> permits id: N, found "M"`.

Archiving a card does not break inbound links either; see "Task links survive state
transitions (TASK-143)" under the documentation gate above.

<!-- skills:auto:start -->
## AI Skills

Generated from `skills/` by `tools/skillgen` — do not edit this block; edit the canonical skill and run `make generate`. Open the linked `SKILL.md` on demand for full guidance.

- **dva** — This skill should be used when the user asks to "build the project", "run tests", "start services", "stop containers", "check logs", "use kubectl", or manage dev infrastructure. Enforces DVA CLI discovery and safe plan-based execution; use raw tools only for configuration validation or when DVA has no equivalent. See `skills/dva/SKILL.md`.
- **dva-ci** — Select, configure, inspect, or run declared DVA CI profiles. Use for CI migration, result reuse, budgets, or overlapping runs. See `skills/dva-ci/SKILL.md`.
- **dva-config** — Use when initializing DVA in a project, or creating, auditing, repairing, or migrating a dva.yml configuration; diagnosing `dva config validate`, `dva show`, or `dva doctor` warnings; separating DVA CLI defects from project configuration and environment issues; or applying DVA across a devbox root and active subprojects. See `skills/dva-config/SKILL.md`.
<!-- skills:auto:end -->
