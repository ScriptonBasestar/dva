# DVA (Dev Virtual Auto)

`dva.yml`로 개발 환경을 일관되게 구성하고, 암호화된 설정과 함께 가상환경부터
네이티브까지 실행하고 테스트합니다.

**제품 특성**: 재사용할 실행 대상은 `stack`, 실행할 조합은 **named plan**으로 선언합니다.
구성과 실행 방식이 달라져도 공통 환경 입력과 의존 관계를 유지합니다. 제품 경계는 [PRODUCT.md](PRODUCT.md#product-boundaries)를 따릅니다.

아래 설치·빠른 시작은 최신 안정 공개판 기준입니다. 공개판과 개발 소스 버전은
[버전 기준](docs/versions.md), 최신 소스의 추가 기능은
[버전과 지원 범위](USAGE.md#버전과-지원-범위), 다음 릴리스의 완료 기준은
[ROADMAP.md](ROADMAP.md)를 확인하세요.

개발 소스의 CI 실행 방식과 같은 장비에서의 대기·결과 공유는 [CI 공용 큐](docs/ci-queue.md)를 참고하세요.
표준 CI 진입점, 재사용 검사와 선택 프로필은 [DVA 표준 CI 계약](docs/ci-standard.md)을 참고하세요.

## Install

DVA는 Go toolchain에서 버전을 고정해 설치하는 방법을 권장합니다. 아래 명령은 GitHub의
Latest Release에서 최신 안정 공개판을 읽어 그 버전으로 고정해 설치합니다.

```bash
# Module install pinned to the latest stable Release
latest_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' \
  https://github.com/ScriptonBasestar/dva/releases/latest)"
version="${latest_url##*/}"
go install "github.com/ScriptonBasestar/dva/cmd/dva@$version"

# Or build locally
make build
./bin/dva version
```

Go가 설치한 바이너리는 `GOBIN` 또는 `$(go env GOPATH)/bin`에 생성됩니다. 해당 디렉터리가
`PATH`에 없으면 추가한 뒤 `dva`를 실행하세요.

Go toolchain 없이 설치하려면 [Latest Release](https://github.com/ScriptonBasestar/dva/releases/latest)에서
OS/architecture archive와 `checksums.txt`를 함께 내려받으세요. 자산 선택과 SHA-256 검증 절차는
[USAGE.md의 설치](USAGE.md#설치)를 따릅니다. Go의 `@latest`는 Release가 아니라 가장 높은
tag를 고르므로 공개판 설치에 쓰지 않습니다([버전 기준](docs/versions.md)).

`make install`은 PATH에서 앞선 다른 `dva`가 새 설치를 가리거나 설치 경로가 PATH에 없으면
경고합니다. `make install`은 DVA 바이너리만 설치합니다. 내장된 `dva`, `dva-ci`, `dva-config` 스킬은
AI 없이 별도 설치합니다:

```bash
dva skill install                         # 사용자 범위, 지원 런타임 전체
dva skill install --runtime codex,claude-code
dva skill install --scope project         # 현재 프로젝트에만 설치
dva skill status --json
dva skill backup list --runtime codex     # 보존된 takeover backup ID 조회
```

충돌 방지·삭제 소유권·런타임별 경로는 [USAGE.md의 스킬 설치](USAGE.md#ai-스킬-설치)를
참조하세요.

## Quick Start

`dva init`(= `dva config init`)이 프로젝트 루트에 `dva.yml`을 자동 감지로 스캐폴딩합니다.
`dva init -t node`처럼 템플릿(minimal, rails, node, python, go)을 지정할 수 있습니다.
기존 `docker-compose.yml`의 `app` 서비스(Ruby/RSpec 앱)를 사용하는 최소 named plan 예시입니다.
`init`의 실제 출력은 감지된 프로젝트 선언에 따라 달라집니다:

```yaml
version: "0.3.0"

stack:
  compose:
    default_runner: compose
    runners:
      compose:
        files:
          - docker-compose.yml

plans:
  local-dev:
    entries:
      - name: compose
default_plan: local-dev

interaction:
  shell:
    description: "Open shell in app container"
    service: app
    command: /bin/bash
  test:
    description: "Run tests"
    service: app
    command: bundle exec rspec
```

```bash
dva ls              # 사용 가능한 커맨드 목록
dva shell           # = dva run shell → docker compose run app /bin/bash
dva test            # = dva run test → docker compose run app bundle exec rspec
dva up local-dev    # 선언한 plan 시작
dva status local-dev # plan 상태 확인
dva down local-dev  # 같은 plan 종료
dva validate        # dva.yml 스키마 검증
dva manifest        # LLM용 전체 커맨드 매니페스트 출력
```

## Commands

`dva --help`와 같은 다섯 그룹입니다. 이름과 한 줄 역할만 싣고, 플래그·동작 상세는
[USAGE.md](USAGE.md#command-quick-reference)를 참조하세요.

- **Core**: `run` — interaction 실행 (`dva shell` = `dva run shell`, run 생략 가능) · `ls` — 커맨드 목록 · `manifest` — LLM용 커맨드 매니페스트 · `version`
- **Project Management**: `show` — 설정 요약 · `config` — `init`/`docs`/`migrate`/`show`/`validate` 서브커맨드 (`dva init`은 top-level alias) · `doctor` — 환경 사전조건 진단
- **Lifecycle**: `up`/`down`/`stop`/`restart`/`status`/`logs`/`build` — 전부 `dva <verb> <plan>` 형태. `down --purge`는 확인 프롬프트를 거칩니다 (`--force`로 생략); `-v`만 붙인 경우는 프롬프트 없이 즉시 볼륨을 삭제합니다
- **Integration Tools**: `compose` — raw Docker Compose passthrough (escape hatch) · `kubectl` — kubectl passthrough (`ktl`은 호환 이름) · `ssh` — SSH agent 컨테이너 관리
- **Advanced Utilities**: `console` — 셸 통합 · `provision` — 프로비저닝 실행 · `skill` — 내장 AI 스킬 설치 관리 · `validate` — dva.yml 검증 (`dva config validate`와 동일)

완전히 인자 없는 lifecycle 동사는 명시된 `default_plan`을, plan이 하나뿐이면 그 plan을
자동 선택합니다. 예외 경로와 `dva up --force`의 whole-stack 위험은
[무인자 lifecycle 선택](USAGE.md#무인자-lifecycle-선택)과
[라이프사이클 플래그](USAGE.md#라이프사이클-플래그)를 확인하세요.

전체 커맨드 레퍼런스: **[USAGE.md](USAGE.md)**

## Configuration

`dva.yml`은 재사용 가능한 실행 대상과 사용자가 호출하는 명령을 선언합니다.

### Stack (인프라 오케스트레이션)

`stack:` 섹션은 실행 가능한 엔트리를 **선언**합니다. 무엇을 어떤 순서로 실행할지는
`plans:`가 정합니다:

```yaml
stack:
  compose:
    default_runner: compose
    runners:
      compose:
        files: [docker-compose.yml]
        project_name: myapp
  kubectl:
    namespace: myapp-dev
  my-staging:
    default_runner: compose
    runners:
      compose:
        files: [docker-compose.staging.yml]
```

> 엔트리에 `order:`를 직접 다는 legacy 형식은 plan 경로에서 읽히지 않습니다. 실행되는 것은
> `plans.*.entries[].order`이며, `dva config migrate`가 변환합니다.

지원 플러그인은 `compose`, `kubectl`, `helm`, `process` 등 3-tier 14종입니다 — 전체
tier 표는 [USAGE.md의 stack](USAGE.md#stack-선언-저장소)을 참조하세요.

### 앱 프로세스 (`native` 러너)

앱 프로세스도 stack 엔트리입니다 — `native` 러너를 쓰는 엔트리 하나가 앱 하나입니다.
전용 섹션이나 전용 명령은 없습니다:

```yaml
stack:
  api:
    description: "REST API server"
    default_runner: native
    runners:
      native:
        dir: services/api
        build: "cargo build --release -p api-server"
        run: "cargo run --release -p api-server"
        env:
          RUST_LOG: debug
    health_checks:
      api:
        type: http
        url: "http://localhost:11200/health"
```

> 엔트리는 `run` 명령 **하나**를 선언합니다. hot-reload처럼 실행 방식이 다르면 별도
> 엔트리(`api-watch` 등)로 선언하고 plan이 고릅니다 — 어느 쪽이 개발용인지는 도구가
> 아니라 plan이 정합니다. `--dev` 플래그는 없습니다.

### Plans (실행 가능한 이름)

`plans:` 섹션이 stack 엔트리·환경·site를 묶어 이름을 붙입니다. 모든 lifecycle 동사는
이 이름을 받습니다:

```yaml
plans:
  local-dev:
    environment: dev
    entries:
      - name: compose
        order: 10
      - name: api
        order: 20
```

```bash
dva up local-dev
dva logs local-dev api      # 엔트리 하나만
dva down local-dev --purge
```

### 기타 설정

- **Legacy modes (v0.5.0 제거)**: 최신 소스는 `modes`·`default_mode`·`--mode/-M`를 거부합니다. 기존 설정은 `dva config migrate`로 변환하고 `plans`·`environments`·`sites`로 이관하세요.
- **Environments** (`--env/-E`): 환경변수 프리셋 + stack 엔트리 필터
- **Tags** (`--tags/-T`): 태그 기반 서비스/엔트리 그룹 필터링 (`--tag` 별칭 지원)
- **Health Checks**: 비-compose 서비스 상태 확인 및 자동 시작
- **Subprojects**: 모노레포 서브프로젝트 참조 (`dva api:test`)
- **Modules**: `.sb/dva/*.yml` 파일로 설정 분리
- **Override**: `dva.override.yml`로 로컬 오버라이드 (필드 레벨 deep merge)

상세 설정 가이드: **[USAGE.md](USAGE.md)**

## LLM Integration

`dva config docs`가 AI 에이전트 가이드(CLAUDE.md/AGENTS.md)를 생성하고, `dva manifest`가
자동화용 구조화 커맨드 매니페스트를 출력합니다. agent-mesh flow로는 `am run
dva-discover`/`dva-improve`(분석·개선)와 `am run dva-diagnose`(환경 점검·에러 분석)가
있습니다. `--json` 플래그 등 전체 통합 표면은
[USAGE.md](USAGE.md#llm-integration)를 참조하세요.

AI 스킬의 정본은 `skills/` 하나입니다. `make generate`는 DVA 소스 checkout 안에서만
생성물을 일괄 갱신합니다 — libgen(fact 블록), `library_reference.txt` 재조립,
flowgen(self-contained agent-mesh flow), skillgen(플랫폼별 스킬 아티팩트) — 사용자나 다른
프로젝트에 설치하는 명령이 아닙니다. checkout 산출물 상세는
[skills target 표](skills/README.md#targets)를 참조하세요.

설치된 바이너리의 `dva skill install`은 내장 `dva`·`dva-ci`·`dva-config` 스킬을 선택한 runtime의
user/project discovery path에 복사합니다. runtime별 경로, per-skill claim과 충돌 거부,
`--takeover` 백업·복원 규칙은 [AI 스킬 설치](USAGE.md#ai-스킬-설치)를 참조하세요.

## Documentation

- [PRODUCT.md](PRODUCT.md) — 제품 가치, 대상 사용자, 현재 범위
- [ROADMAP.md](ROADMAP.md) — 다음 릴리스 목표와 인수 기준
- [SOUL.md](SOUL.md) — 변하지 않는 설계 철학
- [ARCHITECTURE.md](ARCHITECTURE.md) — 시스템 경계와 데이터 흐름
- [USAGE.md](USAGE.md) — 명령과 설정 레퍼런스

## Development

설치된 DVA가 고장 나도 `make recovery-check`로 빌드와 핵심 검사를 직접 실행할
수 있습니다. [DVA 자체 개발의 복구 경로](docs/53-ci-profiles.md#dva-자체-개발의-복구-경로)를 참고하세요.


원격 산출물의 시크릿 전송, GitHub Actions 실행 추적과 OCI digest 검증은
[원격 산출물 작업](docs/62-remote-artifact-jobs.md)을 참고하세요.

```bash
make build      # Build → ./bin/dva
make test       # Run tests
make lint       # Run linters
make fmt        # Format code
make clean      # Clean build artifacts
```

## License

MIT
