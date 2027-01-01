# ARCHITECTURE.md: DVA 설계 구조

이 문서는 현재 소스의 구현 경계, 설정 해석 과정, 실행 책임을 정의한다.
일관된 개발 환경 구성과 암호화된 입력으로 가상환경·네이티브 실행과 테스트를
연결하는 [제품 목적](PRODUCT.md)을 구현한다.
공개 버전은 [버전 기준](docs/versions.md), 플랫폼별 제공 범위는 [사용법의 지원표](USAGE.md#버전과-지원-범위)를 따른다.

## 전체 구조

DVA는 선언된 설정을 바로 실행하지 않는다. 설정 레이어를 병합하고 검증한 뒤 이름 있는
실행 항목을 불변 계획으로 해석하고, 각 엔트리를 해당 runner에 위임한다.

```text
dva.yml
  + .sb/dva/*.yml modules
  + dva.override.yml
  + active subprojects
          │
          ▼
Config Loader → Schema/Semantic Validation → effective config
          │
          ▼
   CLI (internal/cli)
          │
          ├──────────────────────────────────┐
          ▼                                  ▼
 Plan lifecycle 경로                  Interaction/Provision 경로
 (internal/lifecycle/)                (interaction: internal/runner/,
 Resolver → Immutable ExecutionPlan    provision: internal/cli + internal/exec)
 → Orchestrator                       interaction tree 해석
 → backend plugin (14종)              → Compose/Kubectl/Local runner
          │                                  │
          └─── external tools and processes ─┘
```

## 역할 분담

각 계층은 설정 해석, 실행 계획, backend 위임을 분리해 소유한다.

### CLI adapter

- `cmd/dva/`는 최소 진입점만 제공한다.
- `internal/cli/`는 Cobra 명령, 동적 interaction 라우팅, 출력 형식을 담당한다.
- plan 해석과 수명 주기 실행은 configuration/lifecycle 계층에 위임한다.
- interaction은 runner를 선택하고, provision·passthrough 등 명령별 adapter는
  owning config를 선택해 외부 명령을 호출한다.

### Configuration

- `internal/config/`는 `dva.yml`, modules, override, subproject를 로드하고 병합한다.
- `internal/config/schema.json`은 허용되는 설정 구조의 계약이다.
- 구조 검증과 실행 전 semantic warning을 제공한다.

### Resolution and orchestration

- `internal/lifecycle/`는 이름 있는 실행 대상을 불변 `ExecutionPlan`으로 해석한다.
- `order`와 `depends_on`으로 실행 wave를 계산한다.
- teardown은 의존 관계의 역순으로 수행한다.
- 별도의 app lifecycle은 없다. 앱 프로세스도 `native` 러너를 쓰는 stack 엔트리로
  같은 해석 경로를 탄다 (docs/43).
- 실행은 `internal/lifecycle/plugin_type.go`에 등록된 14종 backend plugin에 위임한다
  (compose, helm, kubectl, process, script 등 — 전체 목록은 plugin registry가 원본).

### Runners and execution

- `internal/runner/`는 interaction 단발성 명령을 Compose, Kubectl, Local runner로
  실행한다. provision step은 `internal/cli`가 `internal/exec`로 직접 실행한다. 둘 다
  lifecycle과 독립적인 병렬 경로다.
- `internal/exec/`는 외부 프로세스 실행과 process replacement를 담당한다.
- 외부 도구의 리소스 의미를 DVA가 다시 구현하지 않는다.

### CI verification

`internal/config/`는 선택적으로 채택한 `ci.contract: standard` 진입점을 검사하고,
`ci.checks` 참조를 실행 DAG로 확장한다. 기존 `ci.profiles`도 같은 해석 경로를 쓴다.
`internal/cirun/`은 확장된 DAG를 감독하며, owning config의 canonical root 락과
명시적 공유 자원 락, deadline, process-group 취소, 로컬 결과 기록을 소유한다. CLI는
진입점·프로필과 owning config를 선택하고 계획과 실행 증거를 JSON으로 제공한다. 같은 root는 항상 배타적이고, 다른 root는 같은
`locks` 키를 선언했을 때만 충돌한다. 계약과 실행 규약은
[CI 프로필](docs/53-ci-profiles.md)을 따른다.

### Remote artifact jobs and secret transfer

`internal/secretpush/`는 SOPS 복호화·명시 키 선택·전송과 값 없는 결과 기록을
소유한다. 목적지는 두 가지다: GitHub Actions(github dotenv → repository secret,
`remotetarget`으로 origin 대조)와 Kubernetes(k8s Secret YAML → dev 클러스터의 이름
붙은 Secret). kubernetes 목적지는 `environment: dev`만 받는 기계적 경계를 두고,
선언된 kubeconfig·context로만 접속하며, 매핑된 키만 담은 매니페스트를 stdin apply로
보낸다 — 선언하지 않은 키는 보존되므로 DVA는 매핑 키만, chart는 `existingSecret`
참조로 소유를 나눈다. `internal/jobrun/`는 GitHub workflow ID/run ID, 유한 대기,
재조회와 작업별 결과 기록을 소유하며, `internal/ociverify/`에 공개 OCI 이미지
digest·플랫폼 검증을 위임한다.
CLI는 설정 타입을 runtime 입력으로 변환하고 명시적인 `--with-secrets`만 연결한다.
세 실행 패키지는 lifecycle·runner·cirun을 호출하지 않는다. 설정·결과 계약은
[원격 산출물 작업](docs/62-remote-artifact-jobs.md)이 소유한다.

### Variant comparison

`internal/compare/`는 비교 실행 기록(`.sb/dva/compare/<name>.json`)과 DVA가 만든 snapshot
체크아웃(`.sb/dva/variants/<compare>/<variant>/`)을 소유한다. snapshot은 ref를 커밋으로
고정한 detached worktree다. 회수는 기록된 경로만, force 없이, 깨끗할 때만 한다. 기록은
pid를 담지 않는다. 읽을 때마다 경로, `git worktree list`, 커밋과 각 체크아웃의
`.sb/dva/pids/`로 다시 검증하고, 어긋난 비교안은 stale로 보고만 한다. 이 패키지는
config의 상수와 lifecycle의 프로세스 생존 확인만 쓰며, plan을 시작하지 않는다. 계약은
[비교안 동시 실행 설계](docs/75-variant-comparison-design.md)가 소유한다.

`internal/worktarget/`는 작업 worktree 조회만 소유한다. `git worktree list` 파서와
target provider 인터페이스(`Provider`, 기본 `Git`: 대상 ID는 branch)가 여기 있다.
compare의 `worktree:<id>` 비교안과 `dva target`(TASK-538)이 같은 provider를 쓰며, 이
패키지는 아무것도 시작하거나 지우지 않는다. CLI는 이 패키지를 직접 import하지 않고
`internal/compare`의 target 함수(`TargetCandidates`·`SelectTarget`·`TargetConfigDir`·`VerifyTarget`)로만
읽는다(`tools/archcheck`가 이 방향을 강제한다).

### Issue tracker

`internal/tracker/`는 트래커 항목의 렌더링, redaction, fingerprint를 소유한다. 표준 라이브러리만
쓰며 다른 내부 패키지를 import하지 않는다. `internal/config/`가 `tracker` 블록을 검증하고, CLI가
설정·CI 결과 기록·검증·doctor 결과와 알려진 비밀값을 이 패키지의 입력으로 바꾼다.
dedupe 엔진과 `command` 어댑터도 여기에 있고, 자식 프로세스는 CLI가 넘긴 `internal/exec/`의 실행기로
띄운다. REST 어댑터는 하위 패키지 `github/`·`gitlab/`·`jira/`이고, 토큰을 한 origin에만 보내며 쓰기를 다시 보내지
않는 HTTP 클라이언트 `rest/`를 함께 쓴다. 이 하위 패키지들이 import하는 내부 패키지는 `internal/tracker/` 아래뿐이다.
트래커에 쓰는 명령은 `--report`를 붙인 `dva ci`·`validate`·`doctor`뿐이다. 계약은 [이슈 트래커 연동 설계](docs/76-issue-tracker-design.md)가 소유한다.

### Skill distribution

- `internal/skillinstall/`은 번들된 DVA 스킬의 설치·상태·제거·백업을 담당한다
  (`dva skill install|status|uninstall|backup`).
- `internal/skillclaim/`은 producer 중립 Agent Skills claim 프로토콜로 설치 파일의
  소유권을 판정한다.

의존 방향은 CLI에서 설정 계약을 거쳐 두 병렬 실행 경로로 향한다: plan lifecycle은
`internal/lifecycle/`로, interaction은 `internal/runner/`로, provision은
`internal/cli`의 step 실행기(`internal/exec`)로 내려가며, `internal/lifecycle/`와
`internal/runner/`는 서로 import하지 않는다. Orchestrator가 runner를 호출하는 구조가
아니다.
이 의존 방향은 `tools/archcheck`의 패키지별 허용 목록이 소유하며 `make lint`가 검사한다.

## Source of Truth

| Concern | Canonical Source |
|---------|------------------|
| 사용자 프로젝트 선언 | `dva.yml`과 활성 module/override |
| 허용 설정 구조 | `internal/config/schema.json` |
| 병합과 interpolation 의미 | `internal/config/` 및 merge semantics 문서 |
| 실행 계획 해석 | `internal/lifecycle/` 및 resolution 문서 |
| 외부 명령 실행 | `internal/runner/`, `internal/exec/` |
| 제품 철학과 범위 | `SOUL.md`, `PRODUCT.md` |
| 에이전트 작업 규칙 | `AGENTS.md`, `CLAUDE.md` |

문서가 구현과 충돌하면 코드와 schema를 먼저 확인하고, 의도된 계약이 바뀐 경우 관련
문서를 함께 갱신한다.

## 핵심 도메인 경계

| Concept | Responsibility | Must Not Own |
|---------|----------------|--------------|
| `stack` | 재사용 가능한 logical unit과 runner 선언 | 이번 실행의 최종 선택과 순서 |
| `plans` | 사용자가 실행하는 이름과 entry 선택 | runner 원본 설정의 중복 |
| `environments` | 용도별(개발·테스트·유지보수 등) 변수 세트 선택 — `stg`/`prd` 같은 이름도 변수 세트 라벨일 뿐이다 (경계는 PRODUCT.md) | 실행 host 선택, 해당 환경의 운영 권한 |
| `sites` | local/office/remote/cloud 같은 host 차이 | 애플리케이션 환경 의미 |
| `subprojects` | import된 이름의 parent namespace 노출 | 실행 소유권 (child effective config에 남음) |
| `interaction` | 반복 가능한 단발성 프로젝트 명령 | 서비스 수명 주기 |
| `provision` | 한 번 수행하는 준비·초기화 | 계획을 대신하는 반복 startup |

Import된 plan·interaction·provision은 이름만 parent에 노출되고 실행 소유권은 선언한
child effective config에 남는다 (아래 실행 데이터 흐름 참조).

## 설정 병합 흐름

```text
base dva.yml
    → modules in .sb/dva/
    → dva.override.yml
    → environment/site/plan variables
    → subproject namespace resolution
    → schema and semantic validation
    → effective config
```

- Map section은 key 단위로 병합한다.
- List와 scalar는 뒤 레이어가 교체한다.
- runner나 plugin처럼 구조를 결정하는 필드는 호환되지 않는 override를 거부한다.
- 최종 동작은 원본 파일 하나가 아니라 병합된 effective config를 기준으로 판단한다.

## 실행 데이터 흐름

Lifecycle, interaction, agent discovery는 같은 effective config를 서로 다른 목적으로 사용한다.

시맨틱 검증은 `Config.ValidateDiagnostics()`가 생산자별 심각도와 메시지를 순서대로
수집한다. CLI의 strict 판정은 심각도를 사용하고, 기존 `ValidateWarnings()`는 메시지만
반환하는 호환 API로 남는다. CLI의 텍스트·JSON 표시는 기존 형식을 유지한다.

### Named lifecycle

상태 조회는 CLI의 신호 취소 context를 orchestration, health·endpoint probe와 터널 준비에
전달한다. 취소는 일반 조회 실패와 구분해 부분 결과와 함께 반환하며, 이후 조회를
시작하지 않는다. 터널 manager는 조회가 연 접근 프로세스의 회수만 소유한다.
Down의 best-effort 정리를 위한 내부 상태 관찰은 호출자 취소와 분리해, 취소된 조회를
실행 중이라는 근거로 바꾸지 않는다. 사용자 `status` 명령과 같은 취소 정책이 아니다.

```text
dva up/down/stop/status <name>
    → config load and validation
    → plan/environment/site resolution
    → immutable ExecutionPlan
    → dependency waves
    → runner execution
    → backend별 status와 errors
```

Parent가 import한 `project/plan`도 이름만 parent namespace에 노출될 뿐 실행 소유권은
child effective config에 남는다. Resolver는 child의 stack·environment·site·vars를 사용하고,
CLI와 orchestrator는 같은 child config directory를 runner 파일, process state, hook,
endpoint와 readiness의 기준으로 사용한다. Parent의 같은 이름 선언은 imported plan에
섞이지 않으며 CLI `--var`처럼 문서화된 호출 입력만 추가된다.

작업 워크트리를 실행 대상으로 고르는 `dva target`은 채택한 계약이며 아직 구현되지 않았다.
DVA는 provider 인터페이스와 실패 계약만 소유하고 체크아웃을 만들거나 경로를 추정하지 않는다.
후보 조회는 CE를 DVA의 필수 의존성으로 만들지 않는다.
프로세스 신원은 선택된 설정 디렉터리의 `.sb/dva/pids/`에 남긴다.
명령 형태와 실패 규칙은 [USAGE.md](USAGE.md)가 소유한다.

### Composed lifecycle

```text
dva up/down/stop/status <composition plan>
    → config load and validation (composes:/entries: 상호 배타, composition-of-composition 거부)
    → ResolveCompositionPlan (CalculateWaves 재사용, composed child마다 ExecutionPlan)
    → CompositionOrchestrator.Up: wave 순서·wave 내부 선언 순서로 순차 실행
    → 실패 시 이미 성공한 child를 LIFO로 자동 rollback (plain teardown, --no-rollback로 opt-out)
    → CompositionReport (project 단위 집계, state: up/failed/rolled_back/rollback_failed/not_started)
```

Composition plan(`composes:`)은 이미 import된 child plan(또는 로컬 leaf plan)만 참조할 수
있고, child의 `stack`을 root로 flatten하거나 child `env_file`을 root에 merge하지 않는다.
각 composed child는 Named lifecycle과 동일하게 자신의 owning child effective config(자신의
environment/site/vars/env_file)로 실행되며, root가 개입하는 유일한 지점은
`ComposeEntry.Vars`(문서화된 override, merge 아님)다. `CompositionChildExecutor`가 orchestration
(순서·rollback·리포트)과 child 도달 방식을 분리한다 — 실제 구현(`PlanChildExecutor`)은 Named
lifecycle과 동일한 `Orchestrator`를 child마다 하나씩 재사용하므로, 단독 호출과 composition 안에서
호출된 동작이 동일하다.

*Before(composition 없이)*: `dva up api/dev && dva up web/dev`처럼 import된 이름을 순서대로
직접 호출.
*After*: root가 `workspace: {composes: [{plan: api/dev, order: 0}, {plan: web/dev, order: 1,
depends_on: ["api/dev"]}]}`를 선언하면 `dva up workspace` 한 번으로 같은 순서를 실행하고 실패 시
자동 LIFO rollback을 얻는다 — 기존 `dva up api/dev` 단독 호출은 `workspace`의 존재와 무관하게
계속 동일하게 동작한다.

### Interaction

```text
dva <interaction> or dva run <interaction>
    → built-in command check
    → interaction tree and subproject namespace resolution
    → owner effective config resolution
    → selected runner
    → external command
```

직접 선언이든 import든, interaction은 그 항목을 선언한 effective config가 실행을
소유한다. Parent가 import한 `child/deploy`는 route만 parent에 노출되고, 실행은 child의
`vars`·top-level `environment`·`env_file`과 child config directory를 기준으로 하며,
같은 이름의 parent 값은 섞이지 않는다. Owner 해석은 env 로딩보다 먼저 수행되므로
root `env_file` 실패가 child route를 막지 않는다 (`internal/cli/command_runtime.go`).

### Provision

`dva provision <profile>`도 같은 owner 계약을 따른다. Import된 provision profile은
등록된 이름(canonical/alias)별로 child owner를 기록하고, `internal/cli/provision.go`가
`command_runtime.go`의 owner 해석으로 child effective config와 환경을 선택한 뒤 step을
child config directory 기준으로 실행한다. Local owner 경로는 manifest/show/list 출력에
직렬화하지 않는다.

### Agent discovery

```text
dva manifest / dva ls / dva config show
    → effective project configuration
    → discoverable commands and runners
    → human or agent selects an existing operation
```

에이전트는 manifest에 없는 명령을 추측하지 않으며, mutation 전에 validate와 doctor의
읽기 전용 결과를 우선한다.

## AI 워크플로우 층위

DVA의 AI 지원은 **목적과 실행 모델이 다른 두 층**으로 나뉜다. 이름은 둘 다
"워크플로우"지만 층위가 다르며, 서로 강제로 연결하지 않는다.

| 층 | 위치 | 실행 | 대상 |
|----|------|------|------|
| 오케스트레이션 | `workflows/dva-dogfood/` | 에이전트가 Markdown 스테이지를 상태 모델(`next_prompt`)대로 진행 — 대화형 | DVA **자체**(스킬·프롬프트·CLI) 개밥주기 개선 |
| 실행 프리미티브 | `agent-mesh-flows/` | `am`(agent-mesh) 엔진이 YAML 플로우 실행 — 결정론적 | **사용자 프로젝트**의 `dva.yml` 분석·개선·진단 |

- `agent-mesh-flows`는 단일 프로젝트를 대상으로 하는 결정론적 파이프라인이다.
  `dva-discover`/`dva-improve`/`dva-diagnose`가 `am`으로 실행된다.
- `dva-dogfood`는 다중 repo(스킬·CLI·대상 프로젝트)에 걸친 사람 게이트 기반 탐색 루프다.
  결정론적 DAG로 표현하지 않으며, dva 리포에는 전용 러너가 없다(에이전트가 프롬프트를 직접 진행).
- **경계 원칙**: dogfood는 스킬과 CLI를 **직접** 사용해 결함을 찾는 것이 목적이므로, "프로젝트
  적용" 단계를 `am` 플로우로 우회하지 않는다. 두 층은 목적이 달라 독립적으로 유지한다.
- `skills/`(SKILL.md, 단일 소스)는 두 층이 공통으로 참조하는 DVA 사용·설정 지식이다.

## 상세 문서

- [Configuration Merge Semantics](docs/30-config-merge-semantics.md)
- [Execution Plan Resolution](docs/31-execution-plan-resolution.md)
- [Declarative Stack and Plans](docs/40-declarative-stack-and-plans.md)
- [Command Surface Restructure](docs/43-command-surface-restructure.md) — CLI 동사 단일 세대 수렴 및 hard break 마이그레이션 결정
- [skills/](skills/README.md) — 포터블 DVA 스킬 (단일 소스, 플랫폼별 투영)
- [workflows/](workflows/README.md) — DVA 자체 개선 dogfood 워크플로우
- [USAGE.md](USAGE.md) — CLI와 설정 레퍼런스
- [AGENTS.md](AGENTS.md) — 에이전트 작업 지침과 repository map
