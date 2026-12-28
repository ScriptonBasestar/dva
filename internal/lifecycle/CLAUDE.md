# internal/lifecycle — Lifecycle Plugin Backends

DVA의 실행 엔진. 각 플러그인 타입별로 up/down/stop/status를 구현.

## Plugin Interface

[plugin.go](plugin.go)의 `LifecyclePlugin`과 `PluginContext`가 호출 계약을 정의한다.
플러그인 분류와 생성자는 [plugin_type.go](plugin_type.go)와 [registry.go](registry.go)에 있다.

## Plan Orchestrator

[resolver.go](resolver.go)의 `ResolvePlan`이 계획을 해석한다.
[plan_orchestrator.go](plan_orchestrator.go)의 `materializeResolvedEntry`가
해석된 항목을 실행기로 넘길 형태로 변환한다. `native` 러너는 프로세스 플러그인을 사용한다.
[계획 해석](../../docs/31-execution-plan-resolution.md)에서 실행 순서를 확인한다.

[orchestrator.go](orchestrator.go)에서 실행과 역순 정리를 확인하고,
준비 상태와 출력은 [health.go](health.go)와 [status.go](status.go)를 참조한다.

## Adding a New Plugin

1. `plugin_type.go`에 `PluginXxx PluginType = "xxx"` 추가
2. [설정 타입](../config/lifecycle.go)과 스키마에 새 백엔드의 입력을 반영
3. `xxx.go` 파일에 `LifecyclePlugin` 인터페이스 구현
4. `registry.go`에 등록
