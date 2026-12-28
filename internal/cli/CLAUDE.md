# internal/cli — DVA CLI Commands

Cobra 기반 CLI 명령어 구현. 전역 설정 로드 및 서브커맨드 등록.

## Command Registration

[root.go](root.go)의 `init`에서 명령 그룹과 플래그를 등록한다.
전역 출력 설정은 `PersistentPreRunE`가 `configureAgentOutput`을 호출해 준비한다. 명령별 설정 로드는
`loadConfig`와 실행 경로를 따라 확인한다. 계획과 사용자 명령의 소유자 판정은
[plan_runtime.go](plan_runtime.go)와 [command_runtime.go](command_runtime.go)를 참조한다.

## Dynamic Commands

[root.go](root.go)의 `dynamicRunArgs`가 사용자 명령을 `run`으로 연결한다.
내장 명령과의 충돌은 [reserved.go](../config/reserved.go)에서 확인한다.
동사와 계획의 관계는 [CLI 레퍼런스](../../USAGE.md)를 따른다.

## Embedded Files

`//go:embed`로 포함된 파일:
- `dva_guide_template.txt` — `ai-docs` 명령어용 (`ai_docs.go`)

`library_reference.txt`는 `make generate`가 생성하지만 **embed하지 않음** — am flow가
런타임에 `read_file`로 읽고, `internal/config/removed_keys_test.go`가 corpus로 사용.
Go 팩트(reserved commands, section order)는 `tools/libgen`이 `shared-guardrails.md`에 주입.

## Naming Convention

파일명 = 커맨드명 (예: `compose.go` → `dva compose`, `logs.go` → `dva logs`).
plan 경로를 공유하는 lifecycle 동사는 `plan_lifecycle.go`에 모입니다.
테스트는 `*_test.go`, 복잡한 플래그 테스트는 `*_extra_test.go`.

## Output Formatting

일반 JSON 출력은 [output.go](../output/output.go), 에이전트용 출력 모드 선택은
[agent_output.go](agent_output.go)에서 확인한다.
