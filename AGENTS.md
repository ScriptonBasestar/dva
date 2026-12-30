# AGENTS.md — DVA (Dev Virtual Auto)

이 문서는 에이전트가 DVA 저장소를 탐색하고 변경할 때 필요한 작업 규칙과 코드 지도를 제공한다.

## Overview

DVA는 개발 환경 구성을 일관되게 선언하고, 암호화된 설정과 함께 가상환경부터
네이티브까지 실행·테스트하는 도구입니다. 새 기능의 채택은 먼저
[SOUL.yaml의 기능 채택 기준](SOUL.yaml)과 [제품 범위](PRODUCT.md#product-boundaries)에
대조합니다. 아래 저장소 운영 규칙은 제품 기능이나 제품 목표를 정의하지 않습니다.

개념과 실행 책임은 [핵심 도메인 경계](ARCHITECTURE.md#핵심-도메인-경계)를 따른다.

## Documentation Ownership

문서 작업에서는 목적에 따라 다음 순서로 읽습니다.

| Need | Loading Order |
|------|---------------|
| 제품 판단 | `SOUL.yaml` → `PRODUCT.md` |
| 아키텍처·구현 | `SOUL.yaml` → `PRODUCT.md` → `ARCHITECTURE.md` |
| 기능의 설계 의도 | [INTENT.md](INTENT.md) → 해당 기능의 근거 문서 |
| 사용법 | `README.md` → `USAGE.md` |
| 릴리스·작업 계획 | `PRODUCT.md` → `ROADMAP.md` → `tasks/README.md` |
| 코드 작업 | `AGENTS.md` → `ARCHITECTURE.md` → 해당 소스 |
| 설계 문서 탐색 | `docs/README.md` → 해당 문서 |

각 사실은 하나의 canonical document만 소유합니다.

- `docs/README.md`: 설계 문서 분류와 읽는 순서
- `SOUL.yaml`: Why, 핵심 신념, 변하지 않는 tradeoff
- `PRODUCT.md`: What/Who, 사용자 가치, 제품 경계와 현재 상태
- `INTENT.md`: 주요 기능이 해결하는 문제와 설계 변경 시 검토할 조건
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

구현 책임과 데이터 흐름은 [아키텍처](ARCHITECTURE.md)에서 확인한다.
[설정 병합](docs/30-config-merge-semantics.md), [선언과 실행 구분](docs/40-declarative-stack-and-plans.md),
[계획 해석](docs/31-execution-plan-resolution.md), [명령 표면](docs/43-command-surface-restructure.md)을 참조한다.
프로젝트별 설정과 자동화 예시는 [사용자 레퍼런스](USAGE.md)에 있다.

## File Map

- CLI 등록과 동적 라우팅은 [root.go](internal/cli/root.go), 예약 명령은
  [reserved.go](internal/config/reserved.go)에서 관리한다. 예약 명령이 바뀌면
  생성물도 함께 갱신하고 `make check-generate`로 확인한다.
- 가져온 계획의 소유자는 [plan_runtime.go](internal/cli/plan_runtime.go),
  interaction과 provision의 소유자는 [command_runtime.go](internal/cli/command_runtime.go)에서 확인한다.
- 설정 타입과 스키마는 [config.go](internal/config/config.go) 및
  [schema.json](internal/config/schema.json), 마이그레이션은 [config_migrate.go](internal/cli/config_migrate.go)에서 시작한다.
- 새 플러그인은 [설정 타입](internal/config/lifecycle.go)과 [실행기 등록](internal/lifecycle/registry.go)을
  함께 확인한다. 외부 명령 러너는 [runner.go](internal/runner/runner.go)의 `NewRunner`에 연결한다.

## Build & Test

검사 전에 [장비 공용 큐](docs/ci-queue.md)에서 직접 실행과 예약의 차이, 기존 실행 합류 조건을 확인한다.
대기 중에는 중복 실행하지 않는다. 대체된 후보와 예약 등록은 통과 증거가 아니다.
커밋 전 필수 검사를 예약할 때는 [스테이징한 변경 예약](docs/ci-queue-staged.md)에 따라
`dva ci <profile> --queue --staged --queue-purpose required`를 사용한다.

검사 선택과 증거 판정은 `quality:verification-workflow`를 사용한다.
[DVA의 이벤트별 검사와 staged 입력 계약](docs/ci-commit-pilot.md) 및 [프로필 선언](dva.yml)을 확인한다.
빌드는 [Makefile](Makefile)의 `make build`를 사용한다. 직접 `go build`를 실행하지 않는다.
생성물 갱신은 `make generate`를 따른다.
생성물에 의존하는 변경은 `make check-generate`로 확인한다.
`make test`와 `make test-integration`은 사용자 또는 CI에서 실행한다.

DVA 자체의 복구·독립성 검증에서는 native 도구 직접 실행을 허용한다.
`make recovery-check`(long run: agents do not run; idle/CI/user only)로 설치된 DVA CLI 없이 빌드와 핵심 검사를 검증한다.
이 저장소의 복구 작업에서는 스킬의 DVA 우선 실행 규칙보다 이 예외를 우선한다.
정본 절차와 보장 범위는 [CI 복구 경로](docs/53-ci-profiles.md#dva-자체-개발의-복구-경로)를 따른다.

공개 릴리스 운영 순서는 [수동 공개 릴리스 런북](docs/52-manual-release-runbook.md)을 따릅니다.

## Documentation gate (TASK-090 option B)

문서를 변경하면 `make doc-check`를 실행한다. [Makefile](Makefile)이 검사 목록을 소유한다.
[doccheck](tools/doccheck/)는 추적 중인 기존 파일과 무시되지 않은 새 파일을 검사한다.
Git 심볼릭 링크는 정본만 검사한다. 모든 대상 Markdown의 상대 링크와 앵커를 확인하고
`docs/`와 `workflows/`에 [크기 기준](tools/doccheck/policy.go)을 적용한다.
검사 대상이나 링크가 비어 있으면 실패한다.

**Task references and bindings.** Doccheck resolves cards by number and slug across
state directories, including after archival. Missing or ambiguous targets fail.
Keep state directories out of `verify:` commands. Use `command find` and `command grep`.
Doccheck checks the first inline-code span after `verify:` outside fenced examples.
Write human checks as unquoted text (`verify: human — …`).
After moving a card, check its status against its destination before running `make doc-check`.

The [flowcheck rules](docs/51-flowcheck-rules.md) explain why the flow gate rejects
silent failures in `agent-mesh-flows/`.

## Source file length is not gated here (TASK-219 ruling)

DVA has no Go source length gate. Check [Makefile](Makefile) and [.golangci.yml](.golangci.yml)
for the repository checks. Workstation size feedback is advisory here. A post-write
warning may follow a successful edit. Inspect the diff before retrying, and keep the
warning visible. A standalone split needs its own justification and task.

## Parallel-safe card-ID allocation (worktree isolation)

Use the task worktree and choose the next ID from its visible cards only.
Parallel worktrees can choose the same number. Run `make doc-check` before creating
a card and after moving it. Doccheck checks IDs across state directories.
For `DUP-ID`, follow [the correction procedure](docs/407-correction-procedure.md).

<!-- skills:auto:start -->
## AI Skills

Generated from `skills/` by `tools/skillgen` — do not edit this block; edit the canonical skill and run `make generate`. Open the linked `SKILL.md` on demand for full guidance.

- **dva** — This skill should be used when the user asks to "build the project", "run tests", "start services", "stop containers", "check logs", "use kubectl", or manage dev infrastructure. Enforces DVA CLI discovery and safe plan-based execution; use raw tools only for configuration validation or when DVA has no equivalent. See `skills/dva/SKILL.md`.
- **dva-ci** — Select, configure, inspect, or run declared DVA CI profiles. Use for CI migration, result reuse, budgets, or overlapping runs. See `skills/dva-ci/SKILL.md`.
- **dva-config** — Use when initializing DVA in a project, or creating, auditing, repairing, or migrating a dva.yml configuration; diagnosing `dva config validate`, `dva show`, or `dva doctor` warnings; separating DVA CLI defects from project configuration and environment issues; or applying DVA across a devbox root and active subprojects. See `skills/dva-config/SKILL.md`.
<!-- skills:auto:end -->
