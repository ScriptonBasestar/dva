# DVA 사용 가이드
<!-- size-limit: exempt, ceiling: 168000 bytes, 1600 lines (판정 기준은 lines이고 bytes는 그에 맞춘 보조값이다. 2026-11-06 줄 기준 1367에서 바이트 143360을 넘어 decisions/503에 따라 bytes만 올렸다. lines = 펜스 밖 비지 않은 줄: awk '/^```/{f=!f;next} !f&&NF{n++} END{print n}' USAGE.md, 2026-10-31 1271, decisions/503) -- 이 저장소의 canonical 사용법 문서는 한 파일이라는 것이 의도된 설계다 (TASK-356). 쪼개면 CLAUDE.md/AGENTS.md가 SOUL/PRODUCT/ARCHITECTURE로 나눠 놓은 소유권 경계에 "사용법"이라는 네 번째 축을 새로 만들어야 하고, tools/doccheck의 검사와 여러 카드의 verify 바인딩이 이 경로를 직접 가리킨다. ceiling은 현재치(122KB/1326 prose lines)에 증설 여지를 더한 실제 상한이며, 여기에 닿으면 그때는 분할 근거가 생긴 것이다. -->

> 일관된 개발 환경 구성과 암호화된 입력으로 가상환경·네이티브 실행과 테스트를
> 연결하는 DVA CLI 레퍼런스. 제품 범위는 [PRODUCT.md](PRODUCT.md#product-boundaries)를 따른다.
> 현재 권장 모델은 `stack`을 선언 저장소로 두고, 실제 실행은 `plans`의 이름을 대상으로 수행하는 구조입니다.
> 빠른 시작은 [README.md](README.md), 설계 배경은 [docs/40-declarative-stack-and-plans.md](docs/40-declarative-stack-and-plans.md) 참조.

이 저장소의 `dva ci dev`는 형식·정적 검사와 빌드만 실행하고, `DVA_BASE=<source-ref> dva ci affected`는
변경된 Go 패키지와 역방향 테스트 의존성의 테스트를 실행합니다.
선택기는 merge-base 이후 커밋·staged·unstaged·untracked 입력을 합칩니다. 삭제·이름 변경,
공유 설정·Go 이외의 입력은 전체 Go 테스트로 넓힙니다. 선택 실패나 빈 입력은 실패로 보고합니다.
커밋·전체 검증은 `dva ci commit` / `dva ci full`(long run: agents do not run; idle/CI/user only)을 사용합니다.
에이전트는 개발 호스트에서 허용되는 검사와 시간 예산을 함께 확인합니다.
CI 조회 명령과 호스트 실행 규칙은 [CI 프로필](docs/53-ci-profiles.md)을 참조하세요.
표준 계약 채택 시 `dva ci --list`로 진입점을 찾고
`dva ci <name> --plan`으로 확장된 실행 범위를 확인합니다. 필수 진입점,
선택 프로필과 결과 증거는 [DVA 표준 CI 계약](docs/ci-standard.md)을 따릅니다.
제품별 선행 조건과 기존 필수 검사는 제품 지침에 유지합니다.
로컬 실행별 시간과 느린 단계는 [CI 이력 분석](docs/ci-history-analysis.md)을 참조하세요.

## 버전과 지원 범위

최신 안정 공개판과 개발 소스 버전은 [버전 기준](docs/versions.md)이 소유한다. v0.4.0 tag는
Release 없이 남았으므로 v0.3.0 다음 공개판은 v0.4.1이다. 이 문서는 현재 소스의 사용법도
포함하므로 아래에서 `미공개`인 기능은 최신 공개판 설치만으로 사용할 수 없다.
로컬 빌드는 같은 버전 문자열을 사용할 수 있으므로 `dva version`의 commit도 확인한다.
Release archive의 바이너리는 tag commit을 맨 SHA로, `go install …@vX.Y.Z` 같은 module
설치는 `unknown (module vX.Y.Z)`를, checkout 안의 빌드는 `<revision> (vcs)`를(변경이 있던
tree면 `<revision>-dirty (vcs)`) 보고하며 `--json`의 `commit_source`가 그 출처를 준다.
v0.4.1 이하에서 ldflags 없이 만든 빌드(module 설치·checkout 빌드 모두)와, VCS revision도
module 버전도 없는 빌드(`-buildvcs=false` 등)는 commit을 `dev`로 보고한다
(ISSUE-533).
`dva manifest`으로 설치본의 명령과 프로젝트 선언을 조회한다.

| 기능 | 제공 시점 | 현재 지원·제한 |
|---|---|---|
| named plan, 설정 합성, interaction/provision, subproject, 스킬 설치 | v0.3.0에 포함 | 외부 runner 도구 설치가 필요. 스킬 설치와 런타임 deny 지원은 별개 |
| 로컬 background process | v0.3.0에 포함 | Windows 미지원. 다른 OS의 프로세스 그룹 계약을 사용 |
| `dva ci` | v0.3.0에 포함 | macOS/Linux/BSD에서 감독 실행. Windows는 실행 전 거부. [CI 계약](docs/53-ci-profiles.md) |
| CI `tool_jobs`, Rust 빌드 worker 기본값 개선 | v0.4.1에 포함 | 설정·기존 값 보존·`tool_jobs: 1` 재현은 [CI 계약](docs/53-ci-profiles.md) |
| `config env edit/unseal/seal/show` | v0.3.0에 포함 | Linux/macOS. 쓰기·평문 표시 게이트는 [env bridge](#암호화된-소스-브리지-dva-config-env) 참조 |
| `config env reseal`, init의 SOPS 소스 감지·doctor 안내 | v0.4.1에 포함 | 기존 암호화 소스 갱신과 선언 안내 보완 |
| doctor command 실행 증거·timeout | v0.4.1에 포함 | config cwd, inherited 환경. Unix group 종료, Windows shell-only. [doctor](#doctor) |
| GitHub Secret 전송·artifact job·OCI 검증 | v0.3.0에 포함 | Linux/macOS. github.com의 저장소 수준 Secret과 공개 OCI 대상. [상세 계약](docs/62-remote-artifact-jobs.md) |
| Kubernetes Secret 전송·`secret status` | v0.4.1에 포함 | Linux/macOS, 명시적 dev 대상·kubeconfig·context. [상세 계약](docs/69-kubernetes-secret-target.md) |
| 원격 접근 `tunnel:` | v0.4.1에 포함 | cloudflared, kubectl/helm 엔트리. Windows 미지원. 실제 Access 애플리케이션 터널은 v0.4.1에서도 미검증. [상세 계약](docs/68-remote-access-tunnel.md) |
| `dva version` commit 출처(`--json`의 `commit_source`) | v0.4.2에 포함 | ldflags 없는 빌드는 build info로 commit을 보고. VCS revision도 module 버전도 없으면 `dev` |
| `env_file` 경로 변수 확장, `dva status --all` | v0.4.3에 포함 | 해석되지 않는 경로는 오류. [경로 변수](#env_file-경로의-변수) 절 참조 |
| `agent-deny` | v0.3.0에 포함 | Claude Code만 구현. 다른 런타임의 현황·제약은 [deny 지원표](docs/agent-deny-rules.md#runtime-coverage) 참조 |
| Skaffold 상태 조회 | v0.3.0에 포함 | 시작·종료 adapter는 있으나 `status`는 실제 클러스터 조회 없이 `unknown` 반환 |

설치 archive가 있다는 사실은 모든 기능이 그 OS에서 동작한다는 뜻이 아니다.
개별 backend의 외부 도구·인증 요구사항도 함께 충족해야 한다. 과거 공개 내역은
[CHANGELOG.md](CHANGELOG.md), 다음 릴리스의 채택 범위는 [ROADMAP.md](ROADMAP.md)가 소유한다.

## 설치

`make install`은 PATH에서 앞선 다른 `dva`가 새 설치를 가리거나 설치 경로가 PATH에 없으면
경고합니다.

재현 가능한 기본 설치는 공개 버전을 고정한 Go module 설치입니다. 아래 절차는 GitHub의
Latest Release에서 최신 안정 공개판을 읽어 그 버전으로 고정합니다.

```bash
set -euo pipefail
latest_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' \
  https://github.com/ScriptonBasestar/dva/releases/latest)"
version="${latest_url##*/}"
go install "github.com/ScriptonBasestar/dva/cmd/dva@$version"
go_bin="$(go env GOBIN)"
test -n "$go_bin" || go_bin="$(go env GOPATH)/bin"
"$go_bin/dva" version
"$go_bin/dva" skill install
```

Go의 `@latest`는 Release가 아니라 가장 높은 tag를 고르므로 공개판 설치에 쓰지 않습니다.
특정 작업공간이나 자동화에서는 읽어 온 `version`을 기록해 고정해야 같은 바이너리를 다시
설치할 수 있습니다. 이후 `dva`를 직접 호출하려면 위에서 확인한 `go_bin`을 `PATH`에 추가합니다.

Go toolchain 없이 설치하려면 [Latest Release](https://github.com/ScriptonBasestar/dva/releases/latest)에서
현재 플랫폼의 archive와 `checksums.txt`를 내려받습니다.

| OS | Architecture | Asset |
|----|--------------|-------|
| macOS | Intel | `dva_darwin_amd64.tar.gz` |
| macOS | Apple Silicon | `dva_darwin_arm64.tar.gz` |
| Linux | x86-64 | `dva_linux_amd64.tar.gz` |
| Linux | ARM64 | `dva_linux_arm64.tar.gz` |
| Windows | x86-64 | `dva_windows_amd64.zip` |
| Windows | ARM64 | `dva_windows_arm64.zip` |

macOS Apple Silicon 예시:

```bash
set -euo pipefail
latest_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' \
  https://github.com/ScriptonBasestar/dva/releases/latest)"
version="${latest_url##*/}"
asset=dva_darwin_arm64.tar.gz
base=https://github.com/ScriptonBasestar/dva/releases/download/$version
curl -fLO "$base/$asset"
curl -fLO "$base/checksums.txt"
awk -v asset="$asset" '$2 == asset { found++; line=$0 } END { if (found != 1) exit 1; print line }' \
  checksums.txt | shasum -a 256 -c -
tar -xzf "$asset"
mkdir -p "$HOME/.local/bin"
install -m 0755 dva "$HOME/.local/bin/dva"
"$HOME/.local/bin/dva" version
"$HOME/.local/bin/dva" skill install
```

Linux에서도 같은 절차로 해당 archive를 선택하고 `sha256sum -c`를 사용합니다. Windows에서는
`Get-FileHash -Algorithm SHA256` 결과를 `checksums.txt`의 해당 자산 값과 비교한 뒤 ZIP의
`dva.exe`를 `PATH`에 포함된 디렉터리로 옮깁니다. 체크섬이 다르면 바이너리를 실행하지 말고
파일을 삭제한 뒤 Release 페이지에서 다시 내려받으세요.

## Global Flags

| Flag | Description |
|------|-------------|
| `--debug` | 디버그 로깅 활성화 |
| `--dry-run` | 실행 계획만 표시 (실제 실행하지 않음) |
| `--json` | 전체 JSON 출력. 에이전트 기본값과 `--llm`보다 우선한다. |
| `--llm` | 에이전트용 요약 JSON을 한 줄로 표시한다. 에이전트 환경에서는 자동으로 적용된다. |
| `-o`, `--output` | 형식을 선택한다. `-o json`은 `--json`과 같다. |
| `--summary`, `--full` | 요약 또는 전체 정보를 선택한다. 시간 통계는 `ci history --timing-summary`로 조회한다. |
| `--compact`, `--pretty` | JSON 값은 유지하고 한 줄 또는 들여쓰기를 선택한다. |
| `-q`, `--quiet`, `--verbose` | 구조화 로그를 경고 이상으로 제한하거나 디버그 진단을 stderr에 추가한다. |
| `--max-rows N` | 행을 생략하는 요약에 표시할 양의 행 수(기본 5). `ci history`와 `ci stats`의 `--limit N`은 조회 건수다. |

#### JSON 정보량과 배치

| 정보량 | 들여쓰기 | 한 줄 |
|---|---|---|
| 전체 | `dva ls --json` | `dva ls --json --compact` |
| 요약 | `dva ls --json --summary` | `dva ls --llm` 또는 `dva ls --json --summary --compact` |

정보량이나 배치만 명시하면 전체 JSON과 들여쓰기를 기준으로 해당 선택을 적용한다.
예를 들어 에이전트의 `dva ls --compact`는 전체 목록을 한 줄로 출력한다.
명시적 `--llm`에 `--pretty`를 붙이면 요약을 들여쓰고, `--full`을 붙이면 전체를 한 줄로 출력한다.
`--llm --json`은 순서에 관계없이 전체 JSON과 들여쓰기가 기본이다.
서로 반대되는 정보량·배치 옵션과 지원하지 않는 형식은 실행 전에 거부한다.

각 명령의 `--help`에서 Output 항목으로 지원 범위를 확인한다. 단일 JSON 응답을 제공하는
명령은 공통 옵션을 쓴다. `run`은 `--explain` 또는 `--dry-run`일 때, `provision`은
`--list`일 때 JSON을 선택할 수 있다. `target`은 ID 앞에서 목록을 조회할 때만 출력 옵션을 받는다.
대상에서 실행할 때는 `dva target feature status -o json`처럼 실행할 명령 뒤에 붙인다.
예를 들어 `dva kubectl get pods -o yaml`의 `-o yaml`은 kubectl이 처리한다.
외부 프로그램과 이름이 겹치는 인자는 `dva run app -- --summary`처럼 구분자 뒤에 둔다.
`ci queue window`는 한 줄 출력을 유지한다. 외부 명령에 인자를 전달하는 경로에는 적용하지 않는다.
`-o yaml`은 `ls`, `manifest`, `config show`에서, `-o table`은 `ls`에서,
`-o text`는 `show`, `version`에서 지원한다. 명령별 `-f`와 `--format`도 형식 선택에 참여한다.
`--json -f yaml`이나 `-o table -f json`처럼 형식이 다르면 순서와 무관하게 거부한다.

출력 옵션을 생략하면 `DVA_OUTPUT`을 먼저 확인한다. `llm`이면 요약하고 빈 값이면 자동 감지를 끈다.
환경 변수가 없을 때는 비어 있지 않은 `CODEX_THREAD_ID`, `CLAUDECODE=1` 또는
`AI_AGENT` 값이 `codex`, `claude`, `hermes`, `opencode`, `gemini` 중 하나이면 요약한다.
`dva ci --list`는 기본으로 JSON을 출력한다. 요약은 모든 이름과 계약 리비전을 유지하고
표준 정의는 생략한다. `dva ci --list --json`으로 전체 정의를 볼 수 있다.

`dva ci <profile> --plan`의 에이전트 요약은 표시 한도와 관계없이 모든 단계의 명령,
조건, 의존 관계와 지정된 시간 제한을 유지한다. 실행 위치와 대기 예산은 `dispatch`에서,
선택 범위는 `scope`와 `selection`에서 확인한다. 요약에서 `name`은 `entrypoint`와 같을 때만 생략한다.
`profile.admission`, `profile.purpose`, `profile.timeout`은 각각 `dispatch.admission`,
`dispatch.purpose`, `dispatch.execution_timeout`과 값이 같을 때만 생략한다.
실행 시간 제한이 `dispatch`에 없으면 `profile.timeout`을 확인한다.
선언 여부를 구별하거나 기존 필드 경로를 사용하는 파서는 `--plan --json`을 사용한다.
단계별 환경 변수, 비어 있는 단계 옵션과
재사용 대상 파일·도구·환경 변수 목록은 생략한다. 전체 선언은 `--plan --json`으로 확인한다.
이때도 환경 변수 값은 가린다. 스크립트 내부에서 테스트를 실행하는지는 별도로 확인한다.

에이전트 출력은 DVA가 만드는 JSON 응답에 적용한다. 일반 셸은 기존 출력을 유지한다.
`--llm=false`로 에이전트 기본값을 끌 수 있다. 외부 프로그램에 넘긴 출력과 도움말,
파일로 저장하는 영수증에는 적용하지 않는다. 전용 요약이 없는 문서는 공백을 줄여 출력한다.
스크립트에서 전체 필드가 필요하면 명시적으로 `--json`을 사용한다.

`dva ci queue list --review --llm --max-rows 10`은 저장소·경로·프로필·하위 프로젝트별
요청 수와 서로 다른 커밋 수를 보여 준다. 같은 그룹에 있어도 대체 가능하다는 뜻은 아니다.
`omitted_groups`가 있으면 생략한 그룹 수다. 정리 계획은 digest와 후보 수를 보존한다.
적용 판단 전에는 `dva ci queue prune --plan --json`으로 전체 ID를 확인한다.
기간·목적 제한 없이 [수동 정리](docs/ci-queue-prune.md)할 때는 `dva ci queue clear --scope all --plan`으로 현재 로컬 저장소의 대상을 확인한다.
CI 실행은 단계별 상태 집계와 실패 정보를 표시한다. 실패한 실행의 터미널 로그는 마지막
4096바이트까지 표시하고 전체 기록은 `log_path`로 찾는다. `dva ci logs` 요약은 마지막 N줄이다.
`dva ci metrics-export`는 끝난 실행의 시간을 [Grafana가 읽는 메트릭 저장소](docs/ci-metrics-export.md)로 보낸다. 설정 파일이 없으면 보내지 않는다.

`dva ci logs`는 256 MiB를 넘는 로그와 심볼릭 링크 등 일반 파일이 아닌 로그를 읽지 않고 오류로 끝난다.

### 고정 요청의 구문 확인

`dva ci queue classify -- full --queue --head <전체 SHA> --queue-purpose optional`은
`--` 뒤의 인자를 CI 요청과 같은 플래그 정의로 해석한다. 프로필 하나와 전체 커밋,
목적을 명시한다. `--base`, `--queue-series`, `--priority`, `--rerun`, `--json`도
검사한다. `--wait`, 실행 명령, 중복 옵션과 지원 범위 밖의 플래그는 오류로 끝난다.

커밋 전에는 `dva ci queue classify -- full --queue --staged --queue-purpose required`로
[스테이징한 변경 예약](docs/ci-queue-staged.md)의 구문을 확인한다.
이 경우 `staged`는 `true`이고 `head`는 빈 문자열이다. 실제 검사용 커밋은 접수할 때 만든다.

종료 코드 0이면 표준 출력에 JSON 한 건을 쓴다. `schema`는
`dva-ci-classification/1`, `kind`는 `queue-intake`이며 `profile`, `head`,
`purpose`는 해석한 값이다. 요청 저장소나 프로젝트 설정을 열지 않고 검사도 실행하지 않는다.
커밋 존재 여부와 프로필의 예약 허용, 자원 정책은 실제 접수에서 확인한다.

## Commands

### Command Quick Reference

| Command | Description |
|---------|-------------|
| `dva config init` | 현재 디렉토리에 `dva.yml` 생성 (`dva init` alias 지원) |
| `dva config docs` | 프로젝트 AI 파트너용 CLAUDE.md/AGENTS.md 생성/갱신 |
| `dva config migrate` | legacy compose 선언을 `runners` 형태로 재작성 |
| `dva secret edit <source>` | 선언된 SOPS source를 sops 편집 세션으로 열기 |
| `dva secret reseal <source>` | 선언된 SOPS source를 현재 규칙으로 재암호화 |
| `dva secret push <target>` | 선언된 SOPS 키를 GitHub Actions Secrets 또는 dev 클러스터 Kubernetes Secret에 전송 |
| `dva secret status <target>` | kubernetes 대상 Secret의 존재 여부와 키 이름 대조 보고 (값 미포함) |
| `dva job run <name>` | 저장소 소유 산출물 작업 실행·대기·검증 |
| `dva job status/resume/verify <run-id>` | 기록한 원격 실행 조회·대기 재개·digest 검증 |
| `dva config env edit/unseal` | `env_file` 엔트리의 sops 암호화 소스를 편집/복호화 |
| `dva config env seal/show` | `env_bridge:` 게이트 활성화 시에만: 평문을 암호화/터미널에 표시 |
| `dva run CMD [ARGS]` | `dva.yml`에 정의된 interaction 커맨드 실행 |
| `dva ls` | 실행 가능한 이름과 interaction 목록 표시 |
| `dva manifest` | 자동화용 구조화 command manifest 출력 |
| `dva show` | 선언된 워크스페이스 설정 요약 표시 |
| `dva up <NAME>` | named execution entry 실행 |
| `dva down <NAME>` | named execution entry teardown |
| `dva stop <NAME>` | named execution entry 중지 |
| `dva status [NAME]` | 실행 상태 표시 |
| `dva target <target-id> up\|down\|status\|stop <plan>` | **미구현(채택한 계약)**: provider가 알려주는 작업 워크트리에서 수명주기 실행. [작업 워크트리 대상](#작업-워크트리-대상-미구현) 참조 |
| `dva version` | 버전 표시 |
| `dva skill install/status/uninstall/backup` | 내장 AI 스킬 설치 상태 관리 |
| `dva agent-deny install/status/uninstall` | 에이전트 런타임 deny 규칙 배포 (secret 노출 명령 차단) |

`dva run`은 생략 가능합니다. `dva shell`은 `dva run shell`과 동일합니다.
`namespace:command` 문법도 지원합니다 (예: `dva engine:test`).

### AI 스킬 설치

`make install`은 바이너리만 설치합니다. 바이너리에 포함된 정본 스킬 `dva`, `dva-ci`,
`dva-config`는 AI 에이전트 없이 다음 명령으로 복사 설치합니다. 기본 scope는 `user`,
기본 runtime은 지원 대상 전체입니다.

바이너리 설치는 각 목적지에서 atomic rename을 사용하며, 두 번째 목적지 교체가 실패하면
먼저 교체된 목적지를 가능한 한 이전 파일로 복원합니다. 이는 서로 다른 filesystem을
하나의 atomic commit으로 묶는 보장은 아닙니다. 프로세스 crash·전원 손실·rollback 자체
실패 사이에는 두 경로가 서로 다른 버전을 가질 수 있습니다. rollback이 실패하면 유일한
복구 backup은 지우지 않고 실패 출력과 ledger에 정확한 경로를 남깁니다. 그 파일을 보존한
채 명령의 실패 출력을 확인한 뒤 재실행하거나 수동 복구해야 합니다.

```bash
dva skill install
dva skill install --runtime claude-code,codex,opencode,grok,antigravity,agent-mesh
dva skill install --scope project --runtime codex,opencode
dva skill status --json
dva skill uninstall --runtime grok

# receipt 없는 기존 dva 이름만 백업 후 명시적으로 인수
dva skill install --runtime codex --takeover
# 일반 uninstall은 백업을 복원하지 않음; 명시할 때만 검증 후 복원
dva skill uninstall --runtime codex --restore-takeover-backup
# 보존된 backup ID와 검증 상태 조회; state를 바꾸지 않음
dva skill backup list --runtime codex
dva --json skill backup list --scope project --runtime codex,antigravity

# 실제 파일과 receipt를 바꾸지 않고 충돌까지 미리 검사
dva skill install --dry-run
dva skill uninstall --dry-run --runtime claude-code
```

| Runtime | User scope | Project scope |
|---------|------------|---------------|
| Claude Code | `~/.claude/skills` | `.claude/skills` |
| Codex | `~/.agents/skills` | `.agents/skills` |
| OpenCode | `~/.config/opencode/skills` | `.opencode/skills` |
| Grok | `~/.grok/skills` | `.grok/skills` |
| Antigravity IDE | `~/.gemini/config/skills` | `.agents/skills` |
| Agent Mesh | `~/.config/agent-mesh/skills/dva` | `.agent-mesh/skills/dva` |

프로젝트 scope에서 Codex와 Antigravity IDE는 같은 `.agents/skills`를 공유하므로 한 번만
복사하고 receipt에서 두 runtime의 소유 관계를 함께 기록합니다. 설치 상태는
`$XDG_STATE_HOME/sb/dva/skill-installs/` 아래 receipt로 관리하며, `XDG_STATE_HOME`이 없으면
`~/.local/state/sb/dva/skill-installs/`를 사용합니다.

공유 runtime root 자체의 소유자는 없습니다. 설치기는 각 최상위 스킬마다
`$XDG_STATE_HOME/agent-skills/claims/v1/`에 producer-neutral claim을 기록하며, DVA는
`dva` producer로 자신의 두 이름만 claim합니다. 다른 producer claim, symlink, 특수 파일은
`--takeover`로도 거부합니다. 인수 백업은 DVA state에 남아 있으며 status에서 available/corrupt를
확인할 수 있습니다. `dva skill backup list`는 scope/runtime으로 필터한 receipt-backed backup ID,
대상, 스킬과 무결성 상태를 조회하며 state를 바꾸지 않습니다. 프로젝트 scope에서 runtime들이
공유하는 같은 `(destination, backup_id)`는 중복하지 않고, 서로 다른 backup ID는 별도 행으로
유지합니다. 일반 uninstall은 백업을 보존하고 자동 복원하지 않습니다.
두 위험 옵션은 지원 runtime 전체를 암묵적으로 선택하지 않으며 `--runtime`을 반드시 지정해야
합니다. 공유 목적지에 다른 consumer가 남아 있으면 복원을 거부합니다.

takeover 백업은 `$XDG_STATE_HOME/sb/dva/skill-takeovers/` 아래의 검증된 ID로 계산하며 receipt의
임의 절대경로를 신뢰하지 않습니다. 일반 uninstall로 마지막 consumer를 제거하면 DVA 파일과
claim만 없애고 `backup-only` receipt tombstone을 남깁니다. 이후 명시적 restore가 원본과
manifest를 검증해 성공한 뒤에만 backup과 tombstone을 제거합니다. 보존 범위는 regular
file/directory의 bytes, 상대 경로, 빈 directory, permission bits입니다. symlink와 특수 파일은
거부하며 uid/gid, ACL, xattr, birthtime, sparse/hardlink identity는 보존 계약 밖입니다.
인수 시에는 live 항목을 같은 runtime root의 capture stage로 먼저 atomic rename한 뒤 그 고정된
snapshot에서 durable backup을 만듭니다. 따라서 복사 도중 바뀌는 live tree를 나중에 덮어쓰지
않습니다. 실패 복원 여부가 불확실하면 capture stage와 durable backup을 삭제하지 않고 오류에
recovery artifact 경로를 남깁니다.

Claim 생성·갱신·삭제는 대상 DVA 스킬 이름을 정렬해 잠근 뒤 reservation/generation CAS로 수행합니다.
중간에 남은 non-active claim, claim/receipt 불일치, malformed claim은 자동 추론하지 않고
`recovery-required`로 중단합니다. 포맷과 digest vector는
[Agent Skills claim protocol](internal/skillclaim/PROTOCOL.md)에 고정되어 다른 producer도 같은
계약을 독립 구현할 수 있습니다. 프로세스 crash나 전원 손실을 여러 filesystem에 걸친 하나의
atomic commit으로 보장하지는 않으며, 실패 시 보존된 stage/claim을 오류에 표시해 복구 근거로
남깁니다. 여러 runtime destination은 모두 mutation 전에 preflight하지만, 첫 destination 완료 뒤
두 번째 destination에서 예측 불가능한 I/O 오류가 발생한 경우 전체 destination을 하나의 transaction으로
되돌리지는 않습니다. 원인을 해결한 뒤 같은 명령을 재실행해 수렴시키는 것이 운영 복구 절차입니다.

안전 규칙:

- receipt 없는 동명 스킬이나 symlink는 덮어쓰지 않습니다.
- 설치 뒤 수정된 파일은 update/uninstall하지 않고 `drifted`로 보고합니다.
- `uninstall`은 receipt와 현재 SHA-256이 모두 일치하는 DVA 소유 파일만 제거합니다.
- 과거 이름 `config`는 이름만 보고 삭제하지 않습니다.

Agent Mesh는 DVA namespace 아래에 `dva.md`, `dva-ci.md`, `dva-config.md`를 설치합니다. 이 파일은
frontmatter를 제거하고 canonical body, `references/*`, text `assets/*`를 경로순으로 inline한 생성물입니다.
Agent Mesh가 local bundle을 해석한다고 가정하지 않으므로 local path는 해당 inline anchor로 바꿉니다.
DVA의 책임은 파일 설치와 receipt 검증까지이며,
`am skill sync`의 필요성·결과·다른 native target과의 상호작용은 이 설치 계약의 범위 밖입니다.
Antigravity CLI(`agy`)의 flat skill 형식도 Antigravity IDE와 다르므로 이 runtime 이름은 IDE만 뜻합니다.

#### init (config init)

설정 파일이 없는 위치에서 인자 없이 `dva`를 실행하면 초기화, 기존 설정 지정,
선택적인 AI 지원 경로를 안내합니다. 현재 디렉터리와 상위 디렉터리를 검색하며
`DVA_FILE`이 지정되어 있으면 해당 파일을 사용합니다. 설정이 있으면 기존 도움말을
표시하고, 잘못된 설정은 오류로 보고합니다. `dva --help`는 설정 유무와 관계없이
전체 도움말을 표시합니다. 설정이 필요한 실행 명령은 설정이 없으면 실패하며
`dva config init`을 안내합니다.

```bash
dva config init                  # 자동 감지 기반 dva.yml 생성
dva init                         # 위와 동일 (backward compat alias)
dva config init -t node          # --template: 템플릿 지정 (minimal, rails, node, python, go)
dva config init --recursive      # 서브프로젝트에도 dva.yml 생성
dva config init --devcontainer   # .devcontainer/devcontainer.json 포함 생성
dva config init --all            # 가능한 모든 기능 통합 활성화 (devcontainer 등)
dva init --dry-run               # 생성될 dva.yml만 stdout에 preview하고 파일은 쓰지 않음
```

생성 후 `dva config validate`로 설정을 검증하세요. AI 분석은 선택 사항이며 `am`이 필요합니다.
`am run dva-discover`로 프로젝트와 설정 후보를 확인하고, 기존 설정을 개선하려면 `am run dva-improve`를 사용하고, 전체 재작성은 명시적으로
`am run dva-improve -p mode=rewrite`를 지정한 경우에만 실행하세요.

**dry-run preview (TASK-340, Option A)**: `dva init --dry-run`은 실제 생성과 같은
탐지·템플릿 경로로 생성될 `dva.yml`을 stdout에 출력하지만 `dva.yml`, `.gitignore`,
`.devcontainer/`, 재귀 탐지된 하위 프로젝트에는 파일을 쓰지 않습니다. Compose 파일과
언어 매니페스트를 모두 찾지 못한 경우에도 실패하지 않고, preview할 생성물이 없다는
근거와 다음 조사 경로를 출력합니다.

**생성 근거와 생략 (TASK-250)**: `dva init`은 사람과 agent가 공유하는 하나의 canonical
생성 경로를 거칩니다. 디렉터리에서 검증 가능한 근거만 사용합니다:

- **Compose 파일**이 있으면 그 파일을 참조하는 `stack:` 항목 하나를 생성합니다 (`compose-only`).
- **언어 매니페스트**(`go.mod`, `package.json`, `requirements.txt`/`Pipfile`/`pyproject.toml`,
  `Gemfile`)만 있고 Compose 파일이 없으면 `stack:` 항목을 생성하지 않습니다 (`native-only`).
  DVA는 native run/build 커맨드를 추측하지 않으므로, 검증되지 않은 자리표시자를 넣는 대신
  아예 생략하고 수동으로 `stack.<name>.runners.native`를 채우는 방법을 주석으로 안내합니다.
- 둘 다 있으면 (`hybrid`) Compose 쪽을 검증된 근거로 사용하고, 언어 매니페스트는 정보 제공에만
  씁니다.
- 둘 다 없으면 (`no-discovery`) 아무 파일도 쓰지 않고 수동 작성 절차와 선택 사항인 `am run dva-discover`를 안내합니다.

기존 `dva.yml`은 절대 덮어쓰지 않으며, 다시 실행해도 같은 상태면 아무 것도 바뀌지 않습니다
(idempotent). 단일 검증된 closure에는 `plans:` 없이 bare lifecycle 기본값을 그대로 쓰고,
서로 독립된 closure가 2개 이상 검증됐을 때만 명시적 `default_plan`을 기록합니다 — 지금의
detector는 디렉터리당 검증 가능한 closure를 최대 하나만 식별하므로 이 저장소가 생성하는
`default_plan`은 현재 없습니다. 말뭉치에서 흔한 이름이라는 이유만으로 `local-infra`,
`local-dev`, `full-stack` 같은 이름을 기본값으로 만들지 않습니다 — corpus 빈도는 detector
개선의 입력일 뿐 생성 계약이 아닙니다. 생성된 값은 항상 직접 편집할 수 있는 시작점이며
고정된 스키마 어휘가 아닙니다.

#### docs (config docs)

```bash
dva config docs                  # CLAUDE.md/AGENTS.md 가이드 생성/갱신
```

`docs`는 AI 에이전트가 DVA 환경을 인식하게 만드는 기본 문서를 생성합니다.
(과거 `dva config improve --docs-only`와 동일)

#### migrate (config migrate)

```bash
dva config migrate               # 변경 결과만 출력 (파일은 그대로)
dva config migrate --write       # 실제 적용
dva config migrate ../other-repo # 다른 프로젝트 미리보기
```

compose를 stack 항목에 직접 선언하던 세 가지 legacy 형태 — 이름이 `compose`인
항목에 compose 키를 그대로 둔 형태, `plugin: compose`, 중첩 `compose:` 하위 키 —
를 현재 스키마가 요구하는 `default_runner` + `runners.compose` 형태로 옮깁니다.

```yaml
stack:                          stack:
  compose:                        compose:
    files: [compose.yml]   ->       default_runner: compose
                                    runners:
                                      compose:
                                        files: [compose.yml]
```

바뀌는 항목만 재작성하므로 나머지 줄은 주석·빈 줄까지 원본 바이트 그대로
유지됩니다. `--write` 전에 결과를 메모리에서 먼저 로드해 검증하므로 DVA가 읽을 수
없는 상태로 파일이 남지 않습니다.

파일 전체가 CRLF 개행을 일관되게 사용하면 migrate 파이프라인은 그 스타일을 보존합니다.
기본 미리보기와 `--write`는 같은 변환 결과를 사용하므로 둘 다 CRLF를 유지하며, LF 파일은
LF로 남습니다. LF/CRLF가 섞였거나 lone CR을 쓰는 파일은 이 보존 계약의 대상이 아니며,
migrate는 변환 전에 원본을 그대로 두고 균일한 LF나 CRLF로 바꾸라는 사유를 보고합니다.

v0.5.0에서 `modes`·`default_mode`는 일반 로딩에서 거부되며, 아래 예시는 변환기의 입력 전용입니다.
`modes:` 중 `description` / `stack` / `compose_services` / `endpoint_tags`만 가진 mode는
같은 이름의 plan으로 옮깁니다. `--mode <name>`이 하던 일을 `dva up <name>`이 그대로 하도록
`stack`은 `entries[].name`이 되고, `compose_services`는 선택된 stack 안의 유일한 compose
엔트리에 `services`로 붙습니다. `default_mode`가 변환된 mode를 가리키면 `default_plan`으로
바뀝니다. 그 밖의 필드를 가진 mode, compose 엔트리가 둘 이상이어서 `services`를 붙일 곳이
모호한 mode, 같은 이름의 plan이 이미 있는 mode는 `Left for you`에 사유와 함께 남습니다.
제거된 키가 남은 preview는 부분 결과와 수동 안내를 출력하고 비0으로 종료합니다.
`--write`는 이 경우 파일을 바꾸지 않습니다. 정상 설정인 다른 수동 이관 항목은 기존 안내를 유지합니다.

```yaml
modes:                          plans:
  full:                           full:
    description: "all"     ->       description: "all"
    stack: [compose, api]           entries:
                                      - name: compose
                                      - name: api
```

`tags`는 옮기지 않고 **양쪽에 복사**합니다. `LifecycleEntry.Tags`는 stack 항목
필터링에, `ComposePluginConfig.Tags`는 compose 서비스 필터 기본값에 쓰이는데
legacy 형태에서는 한 키가 두 역할을 겸했기 때문입니다.

#### run

```bash
dva run shell             # interaction 커맨드 실행
dva shell                 # 위와 동일 (run 생략)
dva run -e test           # --explain: --dry-run 별칭으로 실행 계획 표시
dva run -p 8080:80 web    # --publish: 포트 퍼블리시
dva run --project api test  # 서브프로젝트 커맨드 실행
dva api:test              # 위와 동일 (namespace 문법)
```

`--project`와 namespace 문법은 해당 subproject의 effective config로 실행합니다. Child의
`vars`, `environment`, `env_file`을 적용하고 child config directory를 기준으로 삼으며, parent의
같은 이름 값은 섞이지 않습니다.

#### ls

```bash
dva ls                    # 테이블 형식
dva ls -f json            # JSON 출력
dva ls -f yaml            # YAML 출력
dva ls -d                 # 상세 정보 (runner type, service, command)
dva ls --project engine   # 서브프로젝트 engine의 interaction 목록 (-p engine)
```

#### manifest

```bash
dva manifest -f json      # 자동화용 구조화 command manifest
dva manifest -f yaml      # YAML 형식
```

`manifest`는 `ls`와 함께 core discovery surface입니다. 사람이 읽는 실행 이름 목록은 `ls`, command와
flag metadata를 소비하는 자동화는 `manifest`를 사용합니다.

### Project Management

| Command | Description |
|---------|-------------|
| `dva show` | 선언된 워크스페이스 설정 요약 표시 |
| `dva config show` | 최종 병합된 설정 출력 (modules + override 적용 후) |
| `dva config tier-check` | 명시적 어휘 사전으로 배포 용도 입력 비교 (오프라인) |
| `dva config env edit` | `env_file` 엔트리의 `sops_source`를 sops로 편집 |
| `dva config env unseal` | `sops_source`를 복호화해 평문 target 작성 |
| `dva config env seal` | (게이트) 평문 target을 `sops_source`로 암호화 — 신규 생성 전용 |
| `dva config env show` | (게이트) `sops_source`를 복호화해 제어 터미널에만 출력 |

```bash
dva show                  # 등록된 설정 전체 요약
dva show --json           # JSON 출력
dva config show           # JSON 형식 (기본)
dva config show -f yaml   # YAML 형식
```

`dva show --json`과 `dva manifest -f json`/`yaml`은 bare lifecycle이 실제로 선택하는
플랜을 `default_plan`으로, 선택 근거를 `default_plan_source` (`explicit`, `implicit-single`,
`none`)으로 출력합니다. 선택할 플랜이 없으면 `default_plan`은 생략되고 source는 항상
출력됩니다.

### Lifecycle

#### 권장 실행 모델

권장 구조:

- `stack` = 재사용 가능한 실행 대상 선언
- `plans` = 실제 실행 가능한 이름
- `environments` = dev/stg/prd 같은 환경 차이
- `sites` = local/office/remote/cloud 같은 실행 host 차이
- `interactions` = 단발성 편의 명령
- `provision` = 준비/초기화 절차

> DVA는 로컬 개발·유지보수 도구입니다. `environments`의 `stg`/`prd`는 변수 묶음의 이름일
> 뿐 해당 환경을 조작할 권한이 아니며, 원격 대상은 로컬에서 실행할 수 없는 리소스에만
> 선언합니다. 제품 경계는 [PRODUCT.md](PRODUCT.md#product-boundaries)가 소유합니다.

```bash
dva ls
dva show
dva up local-dev
dva status local-dev
dva stop local-dev
dva down local-dev
```

#### named execution entry

실행 명령의 직접 대상은 `stack`이 아니라 `plans.<name>` 입니다.

예:

```bash
dva up local-dev
dva up backend/local-dev
```

`stack`은 선언 저장소일 뿐이며, 실행 표면은 아래 동사 하나뿐입니다. `dva stack`,
`dva app`, `dva infra`, `dva clean`은 제거됐습니다 (docs/43).

| Command | Description |
|---------|-------------|
| `dva up <NAME>` | named execution entry 실행 |
| `dva down <NAME>` | named execution entry teardown |
| `dva down <NAME> --purge` | 볼륨·로컬 이미지·provision 마커까지 제거 (구 `dva clean`) |
| `dva stop <NAME>` | 중지 (제거하지 않음) |
| `dva restart <NAME>` | 재시작 |
| `dva status [NAME]` | 현재 워크스페이스와 runtime 상태 표시 |
| `dva logs [NAME] [ENTRY]` | 로그 보기 (엔트리 지정 가능) |
| `dva build [NAME] [ENTRY]` | 빌드 수행 (엔트리 지정 가능) |

`stop`은 전체 스택·단일 plan·composition 경로 모두 호출자 취소와
SIGINT·SIGTERM·SIGHUP을 전달합니다. 취소되면 이후 대상을 중지하지 않고 실패로
종료하며, 이미 중지한 대상을 다시 시작하지 않습니다.

`status`도 호출자·신호 취소를 runtime 조회, health check, endpoint probe와 조회 전
터널 준비에 전달합니다. 취소하면 수집한 부분 결과를 표시하고 실패로 종료하며 이후
조회를 시작하지 않습니다. 관리 대상 애플리케이션은 변경하지 않고, 조회를 위해 자신이
시작한 터널만 회수합니다. 정상 출력 형식과 일반 조회 오류의 기존 처리 방식은 유지합니다.

```bash
dva up local-dev
dva down local-dev
dva stop local-dev
dva status                # effective default plan 상태; 없으면 전체 상태
dva status local-dev      # 특정 named execution entry 상태
dva status --all          # default_plan과 무관하게 선언된 전체 stack 상태
dva status --json         # JSON 출력
```

`default_plan`이 있으면 인자 없는 `dva status`는 그 plan만 조회합니다. 전체 stack은
`dva status --all`로 조회하며, `--all`은 NAME과 함께 쓸 수 없습니다.

위치 인자로 stack entry 이름을 받는 라이프사이클 동사는 `restart` 하나뿐입니다.
`up`/`down`/`stop`은 위치 인자를 plan 이름으로만 읽으므로, entry 이름을 주면 그것이
선언된 이름이든 아니든 거부합니다 — plan이 없는 설정에서 `dva up s1`은 `s1`이 실제
entry여도 rc=1입니다. `restart`는 선언된 entry 이름을 받고, 선언되지 않은 이름은 오류로
끝냅니다 (rc=1, 아무것도 실행하지 않음).

entry 이름을 받는 것이 `restart`뿐이라, 거기서만 플래그와 이름을 `--`로 끊을 수
있습니다. `dva restart -- <name>`에서 `--` 뒤의 인자는 `-`로 시작하더라도 전부 이름으로
읽히므로, 거기 쓴 플래그는 조용히 버려지지 않고 "모르는 이름"으로 보고됩니다. 뒤에
아무것도 없는 `dva restart --`는 "이름 없음"이며 맨 `dva restart`와 같게 동작합니다 —
**양방향으로** 같습니다. plan이 여러 개고 기본 plan이 없으면 맨 `dva restart`처럼
"plan을 지정하라"며 거부하고, plan이 없는 설정에서는 맨 `dva restart`처럼 선언된 entry를
**전부** stop+start 합니다. 후자가 래퍼 스크립트에 중요합니다: `dva restart -- "$@"`에서
`"$@"`가 비면 master에서는 아무 일도 없었지만 이제는 전체 재시작이거나 rc=1이며, 둘 다
이전 동작이 아닙니다.

기본 plan이 **해석되는** 설정도 같습니다 — `dva restart --`는 맨 `dva restart`처럼 기본
plan을 실행합니다. 이것이 마지막 예외였고 TASK-210에서 없앴습니다. `--`는 구분자이므로
분류되는 것은 그 **뒤**이지 구분자 자신이 아닙니다. 같은 이유로 `dva restart -- s1`은
`dva restart s1`과, `dva restart -- <plan>`은 `dva restart <plan>`과 동일합니다.

이 규칙은 `restart`만이 아니라 `up`/`down`/`stop`에도 그대로 적용됩니다. `dva up --`/
`down --`/`stop --`는 설정 모양과 무관하게 각각 맨 형태와 동일하며, **양방향으로**
같습니다: 기본 plan이 해석되면 그 plan을 실행하고, plan이 없으면 선언된 entry를 전부
다루며 (`dva down --`은 전부 내리고 rc=0), plan이 여럿이고 기본 plan이 없으면 맨 형태와
**같은 문장**으로 거부합니다. `"$@"`가 빌 수 있는 `dva down -- "$@"` 래퍼가 이 동일성이
필요한 자리입니다.

TASK-207은 이 동일성을 `restart` 전용으로 판정했었습니다 — 위치 인자를 받지 않는 동사는
끊을 이름이 없으니 거기 쓴 `--`는 보고할 만한 실수라는 논리였습니다. TASK-216이 그것을
뒤집었습니다: 18쌍(여섯 fixture x 세 동사) 중 12쌍이 맨 형태와 갈렸고 그중 9쌍은 표현이
아니라 **결과**가 달랐습니다. 끊을 이름이 없다는 관찰은 맞지만, `--`는 자기 인자 목록이
빌 수도 있는 래퍼가 쓰는 토큰이고 그 빈 경우가 여기서 깨졌습니다. 지금은 `restart` 6쌍을
더한 24쌍 전부가 맨 형태와 일치합니다.

바뀐 것이 빈 경우뿐이라고 읽으면 안 됩니다. `dva up -- X`가 `dva up X`와 같은 경로를
타는 것은 **보존된** 성질이 아니라 이번에 생긴 성질이고, 그래서 `dva up X`가 이미
허용하던 X는 `-- X` 형태에서도 새로 허용됩니다. 측정값으로: `dva up -- -`와
`dva up -- --debug`, `dva down -- --debug`, `dva stop -- --debug`가 모두 rc=1에서
rc=0으로 바뀌었습니다 — `dva up -`와 `dva up --debug`가 master에서 **이미** rc=0이었기
때문입니다 (`rejectUnknownFlags`는 `parseDvaFlags`가 토큰을 소비한 뒤에야 도달합니다).
동일성이 그대로 적용된 결과이며, `dva up -`가 맨 대시를 받는 것은 TASK-218이 걸어둔
버그입니다. `dva down -- -`는 rc=1로 남습니다 — `teardownCommon`이 `-`를 직접 거부하기
때문입니다.

구분자가 되는 것은 **맨 앞** 하나뿐이며, 이것은 "몇 번째냐"가 아니라 "어디 있느냐"의
문제입니다. `dva up -- --`는 rc=1(`unknown flag "--"`)이고, `dva up --debug --`도
rc=1입니다 — 후자의 `--`는 그 목록의 첫 `--`이지만 맨 앞이 아니기 때문입니다. `restart`는
이름 목록에서 첫 `--`를 위치와 무관하게 끊으므로 `dva restart s1 -- s2`는 rc=0이고,
`dva restart -- -- s1`은 `unknown stack entry "--"`입니다. `build`는 반대 방향으로
갈리며 (`--` 형태가 맨 형태보다 **더** 합니다) 그것은 TASK-217이 다룹니다.

#### 작업 워크트리 대상 (미구현)

채택한 계약이며 **아직 구현되지 않았습니다**(TASK-538). 플래그 없는 `dva up`, `dva down`, `dva status`, `dva stop`은 작업 디렉터리에서 설정을 찾는다.
`dva target <target-id> up|down|status|stop <plan>`은 provider가 정의한 ID(CE는 작업 ID,
worktrunk는 branch)로 고른 체크아웃에서 기존 수명주기를 호출합니다. ID 없이 호출하면 후보만
보여줍니다. ID를 알 수 없거나 모호하거나 조회가 실패하면 시작하지 않고 실패하며, 기본 체크아웃으로
돌아가지 않습니다. 선택은 저장하지 않고 `status`·`stop`마다 다시 조회합니다.

#### 무인자 lifecycle 선택

완전히 인자 없는 `dva up`/`down`/`stop`/`restart`/`build`/`logs`는 명시된
`default_plan`을 선택하고, `plans`가 정확히 하나이면 그 plan을 자동 선택합니다. 여러 plan이
있는데 `default_plan`이 없으면 DVA는 범위를 추측하지 않고 plan 이름을 요구합니다.

- plan이 없을 때 `up`/`down`/`stop`/`restart`는 기존 whole-stack lifecycle 경로를
  사용합니다.
- plan이 없을 때 `build`/`logs`는 primary Compose에 대한 legacy passthrough를 사용합니다.
  다른 stack 엔트리의 native/process runner까지 포함한다는 뜻은 아닙니다.
- `status`는 effective default가 있으면 해당 plan을 조회하고, 없으면 plan이 없는 구성뿐 아니라
  기본값 없는 다중 plan 구성에서도 워크스페이스 전체를 조회합니다.

`build`/`logs`에 plan 대신 Compose option이나 service를 쓰면 legacy primary-Compose
passthrough를 명시적으로 선택한 것입니다. `up`/`down`/`stop`/`restart`에 stack-path flag를
쓰는 경우는 아래 규칙을 따릅니다.

#### 라이프사이클 플래그

플래그 집합은 **이름 없이 실행할 때**와 **named plan을 지정해 실행할 때**가 서로 다릅니다.

**plan 이름 없이 stack-path flag 사용 시** (`dva up`, `dva down`, `dva stop`, `dva restart`)

effective default가 있는데 plan-name 위치에 flag만 남으면 기본 plan 경로가 막히므로,
`dva up <plan> --force`처럼 plan 이름을 명시해야 합니다. 반대로 기본값 없는 다중 plan 구성은
지원되는 stack-path flag가 raw 인자를 남기면 legacy stack 경로를 허용합니다. selector
(`--tag`, `--exclude-tag`)는 범위를 좁힐 수 있지만 `--force`, `--no-wait`, `--dry-run`은
범위를 좁히지 않습니다. 따라서 `dva up --force`는 다중 plan 구성에서도 whole-stack
force-recreate가 될 수 있습니다. 이것은 완전한 무인자 호출이 모호성으로 거부되는 것과 다른
호환 경로입니다. `--`는 여기서 말하는 flag가 아닙니다. 맨 앞의 `--`는 구분자로 소비되므로
기본 plan 경로를 막지 않고 (TASK-210), plan이 없는 설정에서 whole-stack 경로도 막지 않습니다
(TASK-216). 이 검사는 플래그 유효성보다 먼저 돌 수 있으므로, 오타 난 플래그가 먼저 "plan
이름을 쓰라"는 메시지를 받는 경우가 있습니다.

| Flag | Description |
|---|---|
| `--env`, `-E ENV` | `environments` 섹션의 named environment 적용 |
| `--tag`, `--tags`, `-T TAG[,TAG]` | 해당 태그를 가진 lifecycle 엔트리만 포함 |
| `--exclude-tag`, `--exclude-tags TAG[,TAG]` | 해당 태그를 가진 lifecycle 엔트리 제외 |

`dva up`은 위에 더해 다음을 인식합니다.

| Flag | Description |
|---|---|
| `--force` | 이미 실행 중이어도 강제로 재시작 |
| `--no-wait` | 서비스 시작 후 준비 상태를 기다리지 않고 즉시 반환 |

> `--dev`/`--docker`는 `applications:`와 함께 제거됐습니다. 엔트리는 `run` 명령 하나를
> 선언하므로 hot-reload 변형은 별도 엔트리로 선언하고 plan으로 선택합니다.

**named plan 지정 시** (`dva up <NAME>`, `dva down <NAME>`, `dva stop <NAME>`)

| Flag | Description |
|---|---|
| `--force` | 이미 실행 중이어도 강제로 재시작 |
| `--no-wait` | 준비 상태를 기다리지 않고 즉시 반환 |
| `--var KEY=VAL` | 실행 시점 변수 override |
| `-v`, `--volumes` | **`down` 전용** — teardown 시 named 볼륨까지 제거 |
| `--purge` | **`down` 전용** — 볼륨 + 로컬 빌드 이미지 + provision 마커까지 제거 |
| `--dry-run` | 실행 계획만 표시 |

`--volumes`/`--purge`는 파싱은 모든 plan 동사에서 되지만 `down`이 아니면 에러입니다
(`--purge is only supported by down`). 데이터를 지우는 플래그가 조용히 무시되는 경우를
없애기 위한 것으로, `dva up p --purge`는 성공하지 않습니다.

환경/태그는 plan 정의(`plans.<name>`)가 결정하므로, named plan 실행에는 `--env`/`--tag`를 쓸 수 없습니다(`dva up <plan> --env prod`는 `unsupported plan flag: --env`로 거부됩니다).
**"같은 plan을 다른 environment로 한 번만 실행"은 지금은 지원되지 않습니다** — `environment:`가
다른 plan을 하나 더 선언해 복제하는 것이 유일한 방법입니다. plan 간 선언 중복을 alias/extends로
줄이는 안은 TASK-307(설계 승인 대기, `docs/55-plan-alias-extends-design.md`)에서 검토 중입니다.

```bash
dva up --tag db,cache          # db/cache 태그 엔트리만 시작
dva up --exclude-tag heavy     # heavy 태그 엔트리 제외하고 시작
dva up --force --no-wait       # 강제 재시작 후 대기 없이 반환
dva down -E staging            # staging environment 설정으로 teardown
dva up local-dev --force       # named plan을 강제 재시작
```

`--tag`/`--exclude-tag`은 `--exclude-tag=heavy,slow` 형태의 `=` 문법도 지원합니다.

#### 엔트리 부분 실행

개별 엔트리만 돌리려면 그 조합을 plan으로 선언하고 이름으로 실행합니다 —
`dva stack up <entry>` 같은 엔트리 직접 지정 표면은 없습니다.

```yaml
plans:
  db-only:
    entries:
      - name: infra
        runner: compose
        services: [postgres, redis]
```

```bash
dva up db-only
dva logs db-only
dva down db-only
```

`dva logs <PLAN>`과 `dva build <PLAN>`은 plan 엔트리의 `services:`로 범위를 좁힙니다.
`-f`, `--tail 50`, `--no-cache`처럼 **플래그만** 덧붙이면 서브셋이 유지되고
(`compose logs -f postgres redis`), 서비스 이름을 직접 쓰면 그 이름이 서브셋을 대체합니다.
`build`는 여기서 한 번 더 걸러서, compose 파일에 `build:`가 없는 이미지 전용 서비스는
인자에서 빼고, 남는 서비스가 없으면 `nothing to build`만 출력합니다 (TASK-314).

**`dva logs <PLAN>`은 plan이 로그를 낼 수 있는 엔트리를 2개 이상 가지면 엔트리 이름을
요구합니다** — `plan "X" runs N entries with logs; name one: dva logs X <a|b>`로 거부되고,
엔트리가 하나뿐이면 그 엔트리로 자동 선택됩니다. `process`/`native` 러너 엔트리의 로그는
compose를 거치지 않고 `.sb/dva/logs/<entry-name>.log` 파일(마지막 100줄)로 표시됩니다
(`internal/cli/logs.go` `entryLogFile`/`showEntryLogFile`). **stdout과 stderr는 한 파일에
합쳐집니다** — 둘을 나눠 받을 방법은 없습니다. `native`는 별도 플러그인이 아니라 `process`의
별칭이라 (`internal/config/lifecycle.go`) 두 이름의 동작이 같고, `dva up` 출력에도
`[lifecycle] <name> (process)`로 나옵니다.

**`script` 러너는 여기에 해당하지 않습니다.** `runScript`는 자식 프로세스에 stdout/stderr를
그대로 물려 흘려보낼 뿐 파일로 남기지 않습니다 (`internal/lifecycle/script.go`). 따라서
`planLogTargets`는 `ScriptPluginConfig`를 로그 대상에서 제외합니다
(`internal/cli/logs.go`): compose·process·native 엔트리와 섞여도 script 이름은 후보 목록에
나오지 않습니다. script 엔트리만 있는 plan의 `dva logs <plan>`은 로그 파일 없음 오류 대신
출력이 lifecycle 명령을 실행한 터미널에 있음을 안내합니다. lifecycle 명령을 몇 번을 돌려도
`.sb/dva/logs/` 아래에는 script 로그가 생기지 않습니다.

> **완전히 인자 없는 `dva up`은 명시된 `default_plan` 또는 유일한 plan을 선택합니다.** 여러
> plan에 기본값이 없으면 plan 이름을 요구하며, plan이 전혀 없을 때만 선언된 stack 전체를
> 대상으로 합니다. 이 whole-stack 경로의 Compose 러너는 `--profile` 없는
> `docker compose up`이므로 profile 없는 서비스만 뜹니다. 이 경로의 기본을 최소로 유지하려면
> **Docker Compose 네이티브 `profiles:`**로 계층을 나누세요 — 코어 데이터
> (postgres/redis)는 profile 없이 항상 시작하고, 무거운 계층은
> `profiles: [workflow|monitoring|dev-tools|apps]`로 opt-in 합니다. 명시적 서비스 서브셋
> 실행은 `dva up <plan>`(`plans.entries[].services`)을 쓰며, plan이 profile 걸린 서비스를
> 이름으로 지정하면 profile과 무관하게 시작됩니다.

#### 앱 프로세스

`applications:` 섹션과 `dva app` 명령은 제거됐습니다 (docs/43). 앱은 `native` 러너를 쓰는
stack 엔트리로 선언하고 plan으로 조합합니다. 기존 파일은 `dva config migrate`가
`stack.<name>.default_runner: native` + `runners.native`로 변환합니다 —
`dev`/`variants`/`depends_on`/`port`는 변환되지 않으므로 리포트가 이름을 대는 항목만
손으로 옮기면 됩니다.

```yaml
stack:
  api:
    default_runner: native
    runners:
      native:
        dir: ./api
        build: go build -o bin/api ./cmd/api
        run: ./bin/api
        stop_timeout: 40       # 기본값: 10 (초)
        env:
          PORT: "8080"
```

`stop_timeout`은 `dva stop`·`restart`·`down`이 SIGTERM을 보낸 뒤 프로세스가 끝나기를 기다리는
시간(초)입니다. 넘기면 명령이 실패하고 프로세스는 강제로 끝내지 않습니다. 처리 중인 요청을 끝내고
내려가는 서버는 그 한도보다 길게 잡습니다. 예를 들어 Spring Boot는 종료 단계마다 최대 30초를 기다립니다.
`process` 러너에서도 같은 이름으로 씁니다. `stop`과 `restart`는
[호출자가 준 기한](docs/ci-budget.md#external-deadline)이 먼저 오면 그때 멈춥니다.

> **기능 손실**: `applications.<name>.health.required: true`(엄격 준비 상태 — 미달 시
> non-zero exit + `[FAIL]`)에 해당하는 스위치가 plan 경로에는 없습니다. 최상위
> `health_checks`는 `required`를 지원하지 않으며 항상 advisory(exit 0)입니다. 준비 상태
> 실패를 CI에서 실패로 만들려면 지금은 `checks:` 또는 interaction 명령으로 직접 게이트를
> 세워야 합니다.

#### 볼륨·이미지·마커까지 제거 (`--purge`)

```bash
dva down <PLAN> -v            # + 볼륨 제거 (데이터 손실 주의)
dva down <PLAN> --purge       # compose 프로젝트 전체 + 로컬 빌드 이미지 + provision 마커 제거
dva down <PLAN> --purge --force   # 확인 프롬프트 스킵
```

**plan이 services를 고른 경우의 범위** — plan 엔트리에 `services:`가 있으면 `down`과 `-v`는
`compose rm --force --stop [--volumes] <services>`로 실행됩니다. `compose down`에는 서비스
필터가 없어서, 같은 프로젝트의 다른 plan이 쓰는 서비스까지 내려버리기 때문입니다. 그 대신
`rm`은 컨테이너(와 `-v` 시 익명 볼륨)만 지우고 **named 볼륨과 프로젝트 네트워크는 남습니다**.
명령이 stderr에 무엇이 남는지 알려 줍니다.

`--purge`는 이 범위를 프로젝트 전체로 넓힙니다: services 선택과 무관하게
`compose down --remove-orphans --volumes --rmi local`을 실행해 named 볼륨·네트워크·로컬
이미지까지 지웁니다. `docker compose down -v`를 직접 부르는 clean/reset interaction은
`dva down <PLAN> --purge --force`로 대체할 수 있습니다.

`--purge`는 확인 프롬프트를 띄웁니다. 프롬프트에 답할 수 없는 환경(파이프, CI 러너,
`</dev/null`)에서는 아무것도 지우지 않고 **실패**합니다 — 조용히 exit 0으로 끝나
스크립트가 삭제된 것으로 오해하는 일을 막기 위해서입니다. 비대화식 실행에는 `--force`를
명시하세요. 터미널에서 `n` 또는 Enter로 거절한 경우는 그대로 exit 0입니다.

provision 마커는 plan이 아니라 provision 프로파일 단위라서, `--purge`는 설정 디렉토리의
마커를 **전부** 지웁니다 (구 `dva clean`과 같은 사정거리). `--dry-run`을 붙이면 지우지 않고
`would delete provision marker ...`만 출력합니다.

`--purge`에는 hook이 없습니다 — hook을 걸 수 있는 명령은 `down` 자체이므로
`interaction.down.before`/`after`가 `--purge` 실행에도 그대로 돕니다.

#### 환경 분기 (`environment` / `site` / `vars`)

새 구조에서는 실행 이름이 기본 컨텍스트를 담고 있으므로, 환경 분기는 주로 설정의 `plans`에서 결정합니다.
아래 세 항목은 CLI 플래그가 아니라 `plans.<name>` 안의 YAML 필드입니다.

- `environment`: `environments.<name>` 선택
- `site`: `sites.<name>` 선택
- `vars`: 실행 시점 변수 override

권장 방식:

- 기본은 `plans.<name>` 안에 `environment`, `site`를 정의
- 추가 일회성 조정이 필요하면 `--var KEY=VALUE` 같은 명시적 override 사용

### 실행 대상 후보 (`dva target`)

```bash
dva target          # 현재 저장소의 worktree 후보 표
dva target --json   # repository(공통 .git 경로)와 candidates
dva target feat/login up dev        # feat/login worktree에서 dva up dev
dva target main status dev --json   # 기본 체크아웃은 이름으로 지정할 때만
```

- `git worktree list`를 매번 읽고 저장하지 않습니다. KIND는 메인 `default`, 브랜치 worktree `task`(ID=브랜치),
  detached `snapshot`(ID 없음)이며 bare·사라진 worktree는 뺍니다.
- `dva target <id> up|down|status|stop ...`은 실행 직전 경로·저장소·브랜치를 재검증하고 같은 하위 디렉터리에서
  그 동사를 실행합니다. 모르는 ID·`git:` 외 접두·조회 실패는 실행 없이 실패하며 `--json` 등은 동사 뒤에 둡니다.
- 백그라운드 엔트리는 pid 옆 `<name>.identity.json`에 시작 주체(`started_by`: `cwd`·`target:<id>`·`compare:<name>`)와
  경로·저장소·브랜치·커밋을 남기고, 읽을 때마다 pid·경로와 대조합니다. 세션이 끝나도 멈추지 않습니다(자기 프로세스 그룹).
- `status`는 실행 중인 엔트리의 checkout이 시작 때와 다르면 `! <name>: checkout changed since it started
  (branch a → b, commit 1a2b3c4 → 5d6e7f8)` 줄을, `--json`에는 서비스 행의 `drift`를 보입니다. 표시만 하고
  `down`·`stop`은 막지 않습니다. 반영하려면 그 엔트리를 다시 시작합니다.
- Git 2.36 이상이 필요합니다(`worktree list -z`).

### 비교안 동시 실행 (`dva compare`)

같은 plan을 여러 ref에서 동시에 띄워 나란히 보고 내립니다. 설계는
[docs/75-variant-comparison-design.md](docs/75-variant-comparison-design.md)입니다.
이 빌드는 **snapshot 모드**(ref를 detached 체크아웃으로 만듦), **worktree 모드**(이미 있는 작업
worktree를 `worktree:<branch>`로 지정), **config 모드**(`config`: 체크아웃은 하나, 비교안마다 vars와
인스턴스만 다름)를 시작합니다. 한 `up` 안에서 섞어 쓸 수 있습니다.

```yaml
compare:
  layout:
    plan: web-dev
    shared: [api, db]        # 호출한 체크아웃에서 한 번만 시작
    per_variant: [web]       # 비교안마다 자기 체크아웃에서 시작
    ports:
      WEB_PORT: [3001, 3002, 3003]   # i번째 비교안이 i번째 값을 받는다
    variants: { a: main, b: feat/layout-a }   # 인자를 생략할 때의 기본값
```

```bash
dva compare up layout a=main b=feat/layout-a   # 시작 (인자 생략 시 variants:)
dva compare up layout a=main b=worktree:feat/x # b는 feat/x가 체크아웃된 기존 작업 worktree
dva compare up layout a=config b=config        # 같은 체크아웃에서 포트·vars만 다른 두 인스턴스
dva compare up layout --dry-run                # 해석 결과만 표시, 생성·시작 없음
dva compare status layout --json               # 읽기 전용: 출처·커밋·포트·URL·pid·로그 경로·readiness·stale·drift
dva compare down layout b                      # b만 내림 (shared는 남음)
dva compare down layout                        # 전부 내림, 마지막에 shared
```

- 체크아웃은 `.sb/dva/variants/<이름>/<비교안>/`, 기록은 `.sb/dva/compare/<이름>.json`에 둡니다.
  기록에는 pid가 없고, `status`가 매번 파일시스템·Git·프로세스로 다시 검증합니다.
- 포트는 목록 순서대로 배정되고 한번 받은 비교안은 재호출해도 유지됩니다. 점유된 포트,
  짧은 목록, 환경변수가 포트 변수를 덮어쓰는 경우는 **아무것도 만들기 전에** 실패합니다. dva는 포트를 옮기지 않습니다.
- 일부 실패 시 시작된 비교안은 그대로 두고 종료 코드 1로 끝나며, 실패한 비교안·시도하지 않은 비교안과
  되돌릴 정확한 `dva compare down …` 명령(`next`)을 출력합니다. 자동 되돌리기는 없습니다.
  같은 `up`을 다시 부르면 실행 중이 아닌 비교안만 시작합니다.
- `worktree:<branch>`는 `git worktree list`에서 그 브랜치가 체크아웃된 worktree를 찾습니다(provider가
  정한 대상 ID. 지금은 git provider뿐). dva는 그 worktree를 만들거나 지우지 않고 그 설정 디렉터리에서
  프로세스만 시작·중지합니다. 모르는 브랜치, 여러 후보, 조회 실패는 **아무것도 시작하지 않고** 실패하며
  호출한 체크아웃으로 대신하지 않습니다. `status`는 provider를 다시 조회해 경로가 바뀌었거나 사라진 worktree를
  stale로 알립니다. 작업 중 새 커밋이 생겨도 stale이나 drift가 아닙니다.
- `config` 비교안은 호출한 체크아웃을 그대로 쓰고 아무것도 만들지 않습니다. 대신 비교안 이름이
  인스턴스가 되어 `per_variant` 엔트리의 pid·로그가 `.sb/dva/{pids,logs}/<비교안>/`로 나뉘고, compose
  프로젝트 이름은 일반 실행에서 compose가 정하는 이름(첫 compose 파일의 최상위 `name:`, 없으면 그 디렉터리 이름)에 `-<비교안>`을 붙인 것(소문자·숫자·`-`·`_`로 정규화)이 됩니다(일반 `dva up`은 그대로).
  비교안 이름은 plan var `DVA_VARIANT`로도 들어갑니다(OS 환경에 `DVA_VARIANT`가 있으면 시작 전에 거부). `.next`처럼 빌드 상태를 체크아웃에 쓰는 도구
  (`next`, `nuxt`, `nuxi`, `astro`, `gatsby`)를 `per_variant` 엔트리가 실행하는데 그 명령·dir·env가
  `$DVA_VARIANT`를 쓰지 않으면 **아무것도 시작하지 않고** 실패합니다(예: `NEXT_DIST_DIR=.next-$DVA_VARIANT`).
  목록에 없는 도구가 공유 경로에 쓰는지는 dva가 볼 수 없습니다. 소스 브랜치 이름이 `config`면
  `refs/heads/config`로 씁니다.
- `down`은 비교안의 `per_variant`를 먼저 멈춘 뒤 snapshot 체크아웃을 지웁니다. worktree·config 비교안은 프로세스만
  멈추고 체크아웃(worktree와 브랜치, 호출한 체크아웃)은 그대로 둡니다. worktree 비교안에서는 `started_by`가
  `compare:<이 비교>`인 엔트리만 멈추고 나머지(소유자의 `dva up`, `dva target`, 다른 비교, 신원 기록 없음 — compose
  포함)는 `kept`(엔트리 → 이유)로 보고합니다. 그것은 `dva target <id> down`으로 내립니다. 커밋하지 않은 변경이나 추적 안 되는
  파일이 있는 snapshot은 지우지 않고 알립니다(entries는 이미 멈춘 상태). 마지막 비교안이 내려가야 `shared`를 멈춥니다.
  같은 `dva.yml`의 다른 비교가 같은 `shared` 엔트리를 선언했고 그 기록(`.sb/dva/compare/<다른 이름>.json`)이 남아 있으면
  그 엔트리는 멈추지 않고 `kept`로 보고합니다(`shared.kept`: 엔트리 → 쓰고 있는 비교 이름, 표에는 `shared api kept: in use by comparison board`).
  읽을 수 없는 기록도 쓰는 중으로 봅니다. 그 비교의 마지막 `down`이 멈춥니다.
- 같은 이름의 `up`과 `down`은 `.sb/dva/compare/<이름>.lock`을 비차단으로 잡습니다. 이미 다른 `up`/`down`이 잡고 있으면 **아무것도 시작하거나 멈추기 전에** `compare_preflight_failed`로 실패합니다(`--dry-run`은 잠그지 않음). 프로세스가 죽으면 OS가 락을 풀므로 남은 `.lock` 파일은 아무것도 잠그지 않습니다.
- `up`은 시작 전에 `shared` 상태를 읽어 모두 이미 실행 중이면 다시 시작하지 않고 `skipped`로 보고합니다(다른 비교가 띄운 경우 포함).
- 표의 READY: 확실히 실행 중이 아니거나(stopped·exited·pending·failed 등) health가 비어 있지도 `healthy`/`unknown`도 아닌(`unhealthy`·`starting` 등) 서비스나 실패한 check가 있으면 `not ready`(`error`보다 우선), 그 밖에 조회 못 한 엔트리가 있으면 `error`, 서비스·check·오류가 모두 없는 엔트리(컨테이너가 하나도 없는 compose 프로젝트(down 이후 등), script 엔트리 등)나 판단할 수 없는 서비스(health·state `unknown`, phase 없는 kubectl 리소스의 빈 state, helm `deployed`)가 있으면 `-`, 모두 실행 중·healthy일 때만 `ready`입니다(JSON은 원본 `status`).
- `shared` 결과의 엔드포인트 중 비교안의 vars(포트, `DVA_VARIANT`)에 따라 URL이 달라지는 것은 비교안마다 한 번씩, 그 비교안의 값으로 치환되어 `variant` 필드와 함께 나옵니다. 비교안과 무관한 엔드포인트는 한 번만 나옵니다.
- `--json`: 성공은 `{action, compare, plan, shared, variants[], next}` 한 문서입니다. 실패는 기존 실패 envelope에
  `error.code`(`compare_preflight_failed` 시작 전 실패(같은 이름의 `compare up`이 이미 돌고 있을 때 포함), `compare_partial_failure` 일부 시작 후 실패,
  `compare_down_failed` 정리 미완료)와 같은 형태의 `error.result`가 붙습니다. 비교안 결과는
  `started`/`skipped`/`failed`/`not_attempted`/`stopped`/`observed`/`planned` 중 하나이고, `shared`는 `down`에서 `kept`도 될 수 있습니다.

### 문제를 트래커 항목으로 미리 보기 (`dva tracker preview`)

실패한 CI 실행, `dva validate`의 문제, `dva doctor`의 실패한 검사를 이슈 트래커 항목으로 만들면 어떤
제목·라벨·본문이 되는지 보여 줍니다. 트래커에 접속하지 않으며 토큰이 없어도 됩니다.
실제로 보내려면 [CI](#실패를-트래커에-보고하기)나 [validate·doctor](#검증진단-문제를-트래커에-보고하기)의
`--report`를 씁니다.

```yaml
tracker:
  project_key: payments-api          # 필수. 같은 문제를 알아보는 이름 공간
  provider: gitlab                   # github | gitlab | jira | command
  gitlab:
    base_url: https://gitlab.example.com
    project: platform/payments-api
    token_env: DVA_TRACKER_TOKEN     # 환경 변수 이름. 값은 dva.yml에 적지 않습니다
  labels: [dva]
  events:
    ci_failure:
      enabled: true
      profiles: [full]
      include_message: false         # 단계 오류의 첫 줄 (기본 끔)
      log_excerpt: { max_lines: 0 }  # 실행 로그의 마지막 N줄, 0~200 (기본 0)
    validate: { enabled: true, include_warnings: false, include_message: false }
    doctor: { enabled: true, include_message: false }
```

```bash
dva tracker preview ci <run-id>      # 이 머신에 기록된 실패 실행. ID는 앞 8자부터 줄여 쓸 수 있음
dva tracker preview validate         # 현재 검증 문제
dva tracker preview doctor           # 현재 실패한 doctor 검사
dva tracker preview validate --json  # {redaction, notes[], items[]}
```

- 메시지와 로그는 켠 경우에만 나옵니다. 알려진 비밀값은 `[redacted]`로, 알려진 로컬 경로는 `<home>` 같은
  표시로 바꿉니다. 그 뒤에도 비밀값이나 로컬 경로·사용자 이름이 발견되면 발췌 전체가 `excerpt withheld`가 됩니다.
- 비밀값 목록은 **현재** 설정과 환경에서 만듭니다(첫 줄의 `redaction uses current values`). 실행 당시에만 있던
  값은 알 수 없습니다. env 입력을 읽지 못했거나 다른 체크아웃의 실행이면 발췌를 모두 뺍니다.
- `TOKEN`·`SECRET`·`PASS`·`KEY` 등이 든 이름의 변수와 계정 정보·비밀 매개변수가 든 URL은 자동으로 가립니다
  ([이름 규칙](docs/76-issue-tracker-secret-names.md#비밀-이름-규칙)). 다른 이름은 `tracker.secret_env: [NAME]`에 적습니다.
- 8바이트보다 짧은 비밀값은 가리지 않고 `note:`로 경고합니다.
- `limits.max_items_per_run`(기본 5)을 넘는 항목은 `skipped: limit`로 표시합니다.
- `dva ci --project`로 실행한 기록은 그 서브프로젝트의 `tracker` 블록을 씁니다. 블록이 없으면 루트 값을 물려받지 않고 실패합니다.
- `preview doctor`는 네트워크를 쓸 수 있는 검사를 실행하지 않습니다: Docker, `compose config`, 터널, 그리고 `checks:`에
  선언한 `command`·`docker_socket` 검사. 결과에 `note:`로 알립니다. 다만 env 입력을 푸는 sops는 원격 KMS를 호출할 수 있습니다.

provider별 필드와 검증 규칙은 [설정 문서](docs/76-issue-tracker-config.md)에, 가림 규칙과 보장하지 않는 범위는
[텍스트 처리 계약](docs/76-issue-tracker-redaction.md)에 있습니다.

### 트래커 연결 확인 (`dva tracker check`)

`tracker` 블록을 검증하고, 트래커가 응답하는지와 인증이 통하는지 확인합니다. 트래커에 아무것도 쓰지 않으며 이벤트를
켜지 않아도 동작합니다. `provider: github`·`gitlab`·`jira`·`command`를 지원합니다.

```yaml
tracker:
  project_key: payments-api
  provider: github
  github:
    repository: example-org/payments
    token_env: DVA_GITHUB_TOKEN      # 토큰이 든 환경 변수 이름
    # base_url: https://github.example.com/api/v3   # GitHub Enterprise Server
```

```yaml
tracker:
  project_key: payments-api
  provider: gitlab
  gitlab:
    base_url: https://gitlab.example.com   # /api/v4를 뺀 인스턴스 주소
    project: group/payments                # 경로 또는 숫자 ID
    token_env: DVA_GITLAB_TOKEN
    # ca_file: certs/corp-ca.pem           # 시스템 신뢰 저장소에 더할 CA (설정 파일 기준 경로)
```

```yaml
tracker:
  project_key: payments-api
  provider: jira
  jira:
    base_url: https://example.atlassian.net   # /rest를 뺀 사이트 주소
    deployment: cloud                          # cloud | data_center
    project: OPS                               # 프로젝트 키
    issue_type: Bug
    token_env: DVA_JIRA_TOKEN                  # cloud: API token, data_center: personal access token
    email_env: DVA_JIRA_EMAIL                  # cloud 전용: 토큰 소유자의 이메일
    # reopen_transition: Reopen                # dedupe.on_closed: reopen일 때 실행할 전이 이름
```

| provider | `check`가 확인하는 권한 |
|----------|-------------------------|
| `github` | 저장소의 push 권한(`permissions.push`). 없으면 GitHub이 새 이슈의 label을 버립니다. 응답에 `permissions`가 없으면 경고만 냅니다 |
| `gitlab` | 프로젝트의 Planner(접근 수준 15) 이상. Planner가 없는 버전은 Reporter |
| `jira` | 프로젝트의 `BROWSE_PROJECTS`·`CREATE_ISSUES`. `on_open: comment`나 `on_closed: reopen`이면 `ADD_COMMENTS`, `on_closed: reopen`이면 `TRANSITION_ISSUES`도 필요합니다 |

- 토큰에는 이슈 쓰기 범위가 필요합니다(GitHub은 Issues 쓰기, GitLab은 `api`). `check`는 토큰의 범위를 확인하지 않습니다.
- Jira `cloud`는 이메일과 API token의 Basic 인증과 ADF 본문을, `data_center`는 personal access token의 Bearer 인증과
  wiki markup 본문을 씁니다. Jira의 길이 제한을 넘는 본문은 발췌의 가운데를 잘라 보냅니다.
- 토큰은 인증 헤더로만 보냅니다. 값에 공백이나 줄바꿈이 있으면 실패합니다.
- `http` 주소는 loopback에서만 허용합니다. 그 밖에서는 `insecure_http: true`가 필요합니다. 인증서 검증은 항상 합니다.
- `HTTPS_PROXY`·`NO_PROXY`를 따릅니다. 다른 host·scheme·port로 가는 redirect는 따라가지 않습니다.

`command` provider는 직접 만든 CLI를 연결합니다.

```yaml
tracker:
  project_key: payments-api
  provider: command
  command:
    env: [TM_PROJECT]                # 자식에 전달할 변수 이름
    secret_env: [TM_TOKEN]           # 전달하고 출력에서 가릴 변수 이름
    timeout: 20s                     # 작업 하나의 제한 시간, 1s~60s (기본 15s)
    check:   [tm-bridge, check]
    find:    [tm-bridge, find, "{label}"]
    create:  [tm-bridge, create]
    comment: [tm-bridge, comment, "{id}"]
```

```bash
dva tracker check
dva tracker check --json   # {provider, project_key, principal, find_states, find_consistency, status, notes[]}
```

- 명령은 셸 없이 설정 파일의 디렉터리에서 실행됩니다. stdin으로 JSON 요청을 받고 stdout에 JSON 객체 하나를 씁니다.
  형식은 [command 프로토콜](docs/76-issue-tracker-adapters.md#command-어댑터)에 있습니다.
- 명령은 `PATH`·`HOME`·`LANG`과 `env`·`secret_env`에 적은 변수만 받습니다. `env_file` 등 dva.yml이 정한 값은
  전달되지 않으므로 DVA를 실행하는 셸에 설정합니다.
- 블록이 없거나 잘못됐을 때, `secret_env` 변수가 없을 때, 인증이 거부됐을 때는 0이 아닌 코드로 끝납니다.
- 명령이 쓴 메시지와 stderr는 비밀값을 가린 뒤 보여 줍니다. 비밀값 목록을 다 만들지 못했으면 `excerpt withheld`로 바꿉니다.
- 바로 쓸 수 있는 예시가 [CE task board](examples/tracker/ce.yml)와 [bd(beads)](examples/tracker/bd.yml)에 있습니다.
  필요한 도구와 제한 사항은 각 파일의 머리말을 확인합니다.

### 실패를 트래커에 보고하기

`dva ci <profile> --report`는 실행이 끝난 뒤 실패한 단계(프로필 시간 초과면 프로필)마다 항목 하나를 보냅니다.
`tracker.events.ci_failure`가 `enabled: true`이고 그 프로필이 `profiles`에 있어야 하며, `--report`가 없으면
트래커에 접속하지 않습니다. `--project`는 child의 `tracker` 블록을, `--subproject`는 root 블록을 씁니다.

```bash
dva ci full --report            # 실패 시 전송
dva ci full --report=preview    # 접속 없이 보낼 내용과 fingerprint만 출력
```

- 같은 실패는 fingerprint로 알아보고 새로 만드는 대신 댓글을 달거나 다시 엽니다. 결과는 `created`·`commented`·
  `reopened`·`unchanged`·`preview`·`skipped: limit`·`error` 중 하나입니다.
- 결과는 stderr의 `tracker:` 줄과 receipt의 `tracker` 필드에 남고, `--json` 결과에도 포함됩니다. 보내지 않은
  이유(`tracker.skipped`)는 그 명령의 출력에만 있습니다.
- 트래커 오류는 `tracker: error: <kind>: <message>`로만 알립니다. CI 판정, 종료 코드, receipt 상태는 바뀌지 않습니다.
- 전송은 receipt 저장과 CI 락 해제 뒤에 하며 프로필 `timeout`에 포함하지 않습니다. 작업 하나는 `timeout`(기본
  15초), 한 실행 전체는 60초까지입니다. `--json` 출력도 전송이 끝난 뒤에 나오므로 그만큼 늦어질 수 있습니다.
- 성공, busy, 조건 생략, 취소(fail-fast 포함)는 실패가 아닙니다. 신호로 중단했거나 다른 실행의 판정을 받은
  경우에도 보내지 않습니다. `--step` 선택 실행은 고른 원래 프로필로 셉니다.
- 비밀값은 실행 전후의 설정·환경과 단계에 준 환경에서 모읍니다.
- 값을 붙일 때는 `--report=preview`처럼 `=`를 씁니다. `--list`·`--plan`·`--static-only`·`--lookup`·`--dry-run`·
  `--budget`, 그리고 `--wait` 없는 `--queue`와는 함께 쓸 수 없습니다. `--queue --wait`가 실행 전에 시간 초과해
  요청을 비동기로 넘기면 그 요청은 보고하지 않습니다.

### 검증·진단 문제를 트래커에 보고하기

`dva validate --report`는 오류마다, `dva doctor --report`는 통과하지 못한 검사마다 항목 하나를 보냅니다.
`tracker.events.validate`·`doctor`가 `enabled: true`여야 하며, 꺼져 있거나 `--report`가 없으면 접속하지 않습니다.

```bash
dva validate --report           # 전송
dva doctor --report=preview     # 접속 없이 보낼 내용과 fingerprint만 출력
```

- `validate`의 경고는 `include_warnings: true`일 때만 보냅니다. 억제한 항목은 보내지 않습니다.
- `doctor --fix`가 고친 검사는 보내지 않습니다. advisory 검사의 실패는 exit 0이어도 보냅니다.
- 오류 메시지와 검사 결과 문장은 `include_message: true`일 때만 보냅니다. 비밀값은 루트와 선언한 모든
  서브프로젝트에서 모으며, 하나라도 읽지 못하면 발췌를 모두 뺍니다.
- 종료 코드는 트래커 결과와 무관합니다(`--strict` 포함). 트래커 블록이 없거나 잘못됐으면 `tracker: error:` 줄만 냅니다.
  `dva.yml`을 읽지 못하면 아무것도 보내지 않습니다.
- 결과는 stderr의 `tracker:` 줄로 알리고, `--json` 문서에는 `tracker` 객체 `{skipped?, items?, errors?}`가
  추가됩니다. 보낼 문제가 없으면 객체가 없습니다.
- 이름에 비밀값이나 로컬 경로가 든 검사는 이름을 비워 보내고, fingerprint는 그 부분을 가린 이름으로 만듭니다.
  가린 부분만 다른 문제는 항목 하나로 합치고 그 수를 알립니다.
- `--report`를 쓸 때는 인자를 받지 않습니다. `--report preview`는 전송으로 해석되므로 거부합니다.

### 연결된 항목의 상태 (`dva tracker status`, `--with-tracker`)

보고한 항목이 열려 있는지 닫혔는지 읽습니다. 트래커와 receipt에는 아무것도 쓰지 않습니다.

```bash
dva tracker status                          # 이 checkout과 서브프로젝트의 receipt에 남은 항목
dva tracker status --run <run-id>           # 한 실행의 항목
dva tracker status --fingerprint v1-<24자>  # 문제 하나
dva ci status --with-tracker                # 실행 기록에 항목 상태를 붙임
```

- receipt에 남은 id를 먼저 읽고(`status` 작업), id가 없거나 그 id의 항목이 아니면 fingerprint로 찾습니다.
  `--run`의 실행에 남은 항목이 없으면 실패한 단계의 fingerprint를 계산하므로 다른 머신이 만든 항목도 찾습니다.
- 상태는 `open`·`closed`·`not_found` 중 하나이고, 마지막 전송 결과(`last_outcome`)를 함께 보여 줍니다.
- `dva tracker status`는 `tracker` 블록이 없거나 조회가 실패하면 0이 아닌 코드로 끝납니다. 실패는 그 항목에만
  표시하고 나머지 항목은 계속 보여 줍니다. 목록은 `max_items_per_run`개까지입니다.
- `dva ci status`는 `--with-tracker`가 없으면 설정과 비밀값을 읽지 않고 마지막 전송 결과만 보여 줍니다.
  `--with-tracker`는 receipt의 `Root`에 있는 **현재** `dva.yml`로 조회하며 거기에 선언한 트래커 명령을 실행합니다.
  그래서 `Root`가 현재 checkout, 선언한 서브프로젝트, `--root`로 준 경로인 실행만 조회합니다. 그 밖의 경로와
  확인할 수 없는 경로는 설정을 읽지 않고 상태를 비운 채 root마다 경고 한 줄을 냅니다. `--root`가 요청 root로
  고른 실행도 `Root`가 위 경로가 아니면 조회하지 않습니다.
- `--with-tracker`는 항목에 `state`(조회 실패는 `lookup_error`)를 붙이고 종료 코드는 바꾸지 않습니다. 블록이 없는
  root는 경고 한 줄만 냅니다. 전체 조회는 60초까지입니다.

### Integration Tools

| Command | Description |
|---------|-------------|
| `dva compose ARGS` | raw Docker Compose 패스스루 (escape hatch — 내가 소유한 compose를 직접 실행) |
| `dva kubectl ARGS` | kubectl 패스스루 (정본) |
| `dva ktl ARGS` | `kubectl`의 visible compatibility 이름 |
| `dva ssh up/down/status` | SSH agent 컨테이너 관리 |

> `dva infra`는 제거됐습니다 (docs/43). 외부 스택은 stack `source:`가 흡수했으므로
> ([stack.source](#stacksource-외부-스택-소싱) 참조), 해당 엔트리를 plan에 넣고
> `dva up <plan>`으로 실행합니다.

#### ssh up

```bash
dva ssh up                        # 기본값으로 SSH agent 컨테이너 시작
dva ssh up -k ~/.ssh/id_ed25519   # --key: SSH 키 경로 (기본값 $HOME/.ssh/id_rsa)
dva ssh up -u devuser             # --user: ssh-agent 컨테이너에서 사용할 사용자
dva ssh up -v /workspace          # --volume: 마운트할 볼륨 (기본값 $HOME)
```

### Advanced Utilities

| Command | Description |
|---------|-------------|
| `dva console start/inject` | 셸 통합 |
| `dva provision [PROFILE]` | 프로비저닝 스크립트 실행 |
| `dva validate` | dva.yml 스키마 + 시맨틱 검증 (`dva config validate`도 지원) |
| `dva doctor` | 환경 사전조건 및 설정 문제 진단 (`--fix` 자동 수정) |
| `dva tracker check` | 트래커 설정과 인증 확인 (쓰기 없음) |
| `dva tracker status` | 보고한 항목의 열림·닫힘 조회 (쓰기 없음) |
| `dva tracker preview ci <run-id>\|validate\|doctor` | 실패를 이슈 트래커 항목으로 미리 보기 (전송 없음) |
| `dva ci <profile> --report[=preview]` | CI 실패를 이슈 트래커에 보고 (판정은 불변) |
| `dva validate\|doctor --report[=preview]` | 검증·진단 문제를 이슈 트래커에 보고 (종료 코드는 불변) |
| `dva completion [bash\|zsh\|fish\|powershell]` | 셸 자동완성 스크립트 생성 |

#### provision

```bash
dva provision             # default 프로필 실행
dva provision setup       # 특정 프로필 실행
dva provision --list      # 사용 가능한 프로필 목록
```

#### doctor

```bash
dva doctor                # 환경 사전조건 체크 (Docker, compose 파일, .env 등)
dva doctor --fix          # 수정 가능한 문제 자동 해결
dva doctor --json         # JSON 출력
dva doctor --strict       # 빌트인 체크 실패도 exit≠0 (기본은 advisory — 사용자 checks:만 게이트)
```

빌트인 체크는 기본이 **advisory**입니다: 실패해도 전체 exit 0일 수 있고, 사용자 정의
`checks:` 실패만 비-0을 만듭니다. CI에서 “doctor가 통과 = 전부 통과”가 필요하면
`--strict`를 사용하세요 (`dva config validate --strict`와 같은 관례).

최신 소스의 사용자 `type: command` 검사는 `dva.yml` 디렉터리에서 실행합니다.
환경은 DVA 프로세스에서 상속하며, doctor가 mise를 활성화하거나 `env_file` 값을
명령에 주입하지 않습니다. `timeout: "30s"`처럼 command 검사에 양의 Go duration을 지정할 수 있고
생략 시 기존 10초 제한을 사용합니다. JSON의 command 실행 증거는 자식 종료 코드,
timeout과 실행 시간을 구분합니다. `command.shell_argv`와 `command.cwd`는 실행
경계를, `command.exit_code`는 실제 자식 종료 코드(0 포함)를 나타냅니다.
`command.timed_out`와 `command.error_classification`은 timeout·signal·시작 오류를
구분하며, timeout/시작 실패에는 실제 exit code가 없을 수 있습니다.
신호로 종료된 명령은 `command.exit_code`가 `-1`이고 Unix에서는 `command.signal`이
`SIGTERM`처럼 종료 신호 이름(표에 없는 신호는 번호)을 기록합니다.
`command.launch_error`는 셸 미발견과 프로세스 시작 실패를 구분하며 원문 OS 오류는
출력하지 않습니다. stdout/stderr와 환경값은 자동 수집하지 않습니다.
Unix 지원 플랫폼에서는 timeout 시 셸 process group을 종료합니다. Windows에서는
기존 셸 프로세스 종료만 제공하며 자식 process tree 종료는 보장하지 않습니다.
Windows command 검사에 background/장기 자식을 실행하는 용도로 사용하지 마세요.
도구 준비 성공과 품질 검사 성공을 구분하는 운영 사례는
[프로젝트 개발도구 검증 기록](docs/74-project-local-tooling-verification.md)을 따릅니다.

빌트인 체크 항목:
- Docker 소켓 권한 및 데몬 접근 가능 여부
- Compose 파일 존재 여부 및 project name 정합성
- 선언된 `env_file`이 **로드 가능한지** (존재 여부가 아니라 실제 파싱까지 — 누락된 선택
  파일은 진단에서 제외, 단 `sops_source`를 선언한 target은 별도 행으로 보고). 실패 시 `Environment input is UNAVAILABLE: <이유>` 한 줄과
  `Fix env_file entry: <선언한 경로>` 힌트를 출력합니다
- 환경 입력이 불완전하면 Compose 존재/해석 체크는 실행하지 않고
  `(skipped: environment input unavailable)` 행으로 표시합니다 — 값이 채워지지 않은
  환경에서 경로를 해석하면 멀쩡한 설정을 MISSING으로 보고하기 때문입니다. 이때 기본
  exit는 0이고, `--strict`에서만 1입니다 (아래 [환경 입력이 불완전할 때](#환경-입력이-불완전할-때) 참조)
- `env_file` 경로의 해석되지 않은 참조, 로드한 값에 남은 참조 (아래
  [env_file 경로의 변수](#env_file-경로의-변수) 참조). 기본 exit는 0, `--strict`에서만 1입니다
- Stack 엔트리 참조 파일 존재 여부
- `.sb/dva/`가 `.gitignore`에 포함되어 있는지
- devcontainer 설정 시 `devcontainer.json` 존재 여부
- `dva.yml`의 `checks` 섹션에 정의된 사용자 커스텀 체크

#### completion

```bash
dva completion bash         # Bash 자동완성 스크립트 생성
dva completion zsh          # Zsh 자동완성 스크립트 생성
dva completion fish         # Fish 자동완성 스크립트 생성
dva completion powershell   # PowerShell 자동완성 스크립트 생성
```

현재 셸 세션에 즉시 로드하려면 `source <(dva completion bash)` (zsh/fish도 동일 패턴).
영구 설치는 셸별로 다릅니다 — 예를 들어 bash는 `dva completion bash >
$(brew --prefix)/etc/bash_completion.d/dva` (macOS) 또는
`dva completion bash > /etc/bash_completion.d/dva` (Linux). 셸별 정확한 설치 경로와
전제조건(예: bash-completion 패키지)은 `dva completion <shell> --help`를 참조하세요.

#### config tier-check

배포 용도 입력을 교체하기 전에 프로젝트가 확인한 기존 설정의 의미와 새 입력이
일치하는지 비교합니다. DVA의 기존 `environments` 키, plan 이름, 실제 대상 ID는
그대로 사용합니다. 이 진단은 명시적으로 전달한 값만 처리하며
프로젝트 설정이나 환경변수를 읽어 배포 대상을 고르거나 실행하지 않습니다.

```bash
dva config tier-check --vocabulary ./environment-vocabulary.json \
  --target billing-stage-01 --effective-tier staging --proposed-tier stg \
  --runtime-mode prod --json
```

`--target`은 프로젝트가 이미 확인한 대상의 식별자로, 원문을 보존합니다.
`--effective-tier`는 프로젝트의 기존 설정을 해석하여 얻은 **정식** 배포 용도입니다.
기존 프로필 이름 자체를 입력하거나 이름에서 용도를 추정하지 않습니다.
`--proposed-tier`와 `--runtime-mode`는 사전의 각 축에서 정규화하며, 등록되지
않은 값, 대소문자 및 공백이 달라진 값은 오류입니다.

`--vocabulary`에는 사용자가 신뢰하는 명시적 JSON 사전 경로를 전달합니다.
사전은 `schema_version: 1`과 두 축의 정식 값 → 별칭 배열을 포함합니다.
아래 예제는 파일 형식의 일부 값만 보여줍니다. 실제 검증에는 제품이 채택한 사전을
사용해야 하며 DVA는 특정 사전의 출처나 버전을 자동으로 찾지 않습니다.

```json
{
  "schema_version": 1,
  "aliases": {
    "deployment_tier": {"staging": ["stg"], "production": ["prod", "prd"]},
    "runtime_mode": {"production": ["prod"]}
  }
}
```

각 축은 필수이며, 별칭은 배열로 선언합니다. 중복 JSON 키, 같은 축 내의 중복 토큰이나
유효하지 않은 토큰은 오류입니다.
축 간 별칭 중복은 각각 독립적으로 해석합니다. 결과의 `status`는 다음과 같습니다.

| 상태 | 결과 |
| --- | --- |
| `consistent` | 두 배포 용도가 일치함 (종료 코드 0) |
| `conflict` | 두 배포 용도가 다름 (종료 코드 1) |
| `unverified` | 비교할 용도 중 하나 이상 누락됨 (종료 코드 0) |

`unverified`는 일치 확인을 뜻하지 않습니다. 잘못된 입력·파일은 종료 코드 1입니다.
`--json`은 원문 대상 ID, 전달한 입력 값과 정규화 결과, 상태를 JSON 문서로 반환합니다.
일치 결과는 전달된 배포 용도만 비교한 증거이며, 실제 자원 선택, 권한, 보안 정책,
실행 동작 또는 배포의 호환성을 검증하지 않습니다.

#### config validate

```bash
dva config validate                  # 스키마 + 시맨틱 검증
dva config validate --fix            # compose 파일 project name 불일치 자동 수정
dva config validate --strict         # drift 경고 시에도 검증 실패 처리
dva config validate --show-ignored   # 억제된 항목을 하나씩 펼쳐 보기
dva config validate --suggest-ignore # 현재 suggestion을 붙여 넣을 수 있는 블록으로 출력
```

`--strict`는 진단이 선언한 심각도로 시맨틱 경고를 판정합니다. stack에 plan이 없다는
정보 안내는 실패시키지 않으며, 메시지의 아이콘이나 문구가 판정을 바꾸지 않습니다.
기존 경고 문구·순서와 JSON의 `semantic` category는 유지합니다.

compose 파일에 대한 config drift 경고는 두 방향을 따로 검사합니다. 등록됐지만 디스크에
없는 파일은 `compose file "..." is configured by dva.yml but does not exist`로 보고합니다.
반대로 디스크에는 있지만 어떤 `runners.compose.files`에도 등록되지 않은 파일은
`... no stack entry lists them under runners.compose.files`로 보고합니다 — 등록된 파일이
실제로 존재하면 그것만으로 drift가 아닙니다. 후자의 스캔 범위는 dva.yml이 있는 루트
디렉터리 + (`source:`가 없는) root stack 엔트리가 참조하는 compose 파일들의 디렉터리 +
그 파일들이 `include:`로 도달하는 하위 파일들의 디렉터리이며, `source:`로 선언된 외부
코퍼스는 dva.yml이 전체를 알 필요가 없으므로 스캔 대상에서 제외됩니다. 의도적으로 등록하지
않은 파일은 아래 `drift_ignore`로 억제합니다.

**억제 수단 (`suggestion_ignore` / `suggestions` / `drift_ignore`)**

세 키 모두 경고를 목록에서 빼지만, **빠졌다는 사실 자체는 뺄 수 없습니다** — 억제 건수는
항상 요약 줄에 남고 끄는 스위치가 없습니다 (설계 근거: [docs/56](docs/56-suppression-ergonomics-design.md)).

```yaml dva.yml
# 기존 문자열 형식도 계속 지원합니다.
suggestion_ignore:
  - "release*"
  # 객체 형식은 억제 이유와 허용 범위를 기록합니다.
  - pattern: "benchmark-*"
    reason: CI 전용 벤치마크
    max_matches: 2

# suggestion 소스 종류를 통째로 끔. 생략하거나 키가 없으면 켜진 상태
suggestions:
  makefile: false
  package_json: true

# 자동탐지됐지만 어떤 stack 엔트리도 등록하지 않은 compose 파일 억제.
# 탐지 대상은 dva.yml 디렉터리 + 루트 엔트리가 등록한 compose 파일의 디렉터리 +
# 거기서 `include:`로 도달하는 디렉터리이므로, 하위 디렉터리 파일은 경로로 씁니다
drift_ignore:
  - "compose.ci.yaml"
  - "compose.*.experimental.yaml"
  - "infra/compose.ci.yaml"
```

```
✅ dva.yml is valid (2 suggestions, 1 drift file ignored by dva.yml)
```

- `--show-ignored`는 억제된 항목을 한 줄씩, 그것을 가린 dva.yml 줄과 함께 보여줍니다:
  `[info] ignored: suggestion "release" — suggestion_ignore: release*`
- `suggestion_ignore` 항목은 기존 문자열 또는 `pattern`/`reason` 객체입니다. 객체의 glob
  패턴에는 양의 `max_matches`가 필수이고, 정확한 이름 패턴에는 생략할 수 있습니다.
  `max_matches`는 실제로 숨긴 **미포장** suggestion만 셉니다. 이미 interaction이 덮은
  타겟과 앞선 규칙이 먼저 숨긴 타겟은 소비하지 않습니다. 범위를 넘으면 경고하고
  `--strict`에서는 실패합니다. `--show-ignored`에는 객체의 `reason`도 함께 표시됩니다.
- 가리는 대상이 하나도 없는 패턴은 플래그 없이도 경고합니다:
  `[warn] stale ignore: suggestion_ignore[0] "vanished" matches no Makefile target or package.json script`.
  dva.yml의 결함이지 이번 실행의 세부사항이 아니기 때문입니다.
- `drift_ignore`는 **등록되지 않은 파일** 규칙에만 적용됩니다. 등록됐는데 디스크에 없는 파일과
  compose에 없는 서비스를 참조하는 interaction은 `dva up`이 실패하는 상태라 어떤 ignore도
  적용되지 않습니다. 패턴은 dva.yml 기준 상대 경로와 대조하며 디렉터리 구분자를 넘지 않습니다.
- 시맨틱 경고(`ValidateWarnings`)에는 억제 수단이 없습니다. 경고가 틀렸다면 규칙을 고칩니다.
- `--suggest-ignore`는 현재 남은 suggestion을 `suggestion_ignore:` 블록으로 출력만 합니다.
  dva.yml을 대신 고치지 않습니다 — 무엇을 가리는지 읽고 붙여 넣는 절차가 요점입니다.

suggestion 자체도 좁혀져 있습니다. 이미 어떤 interaction이 `make <target>` /
`pnpm|npm|yarn <script>`로 실행하는 타겟(이름이 달라도), `docker-*`·`compose-*`·`k8s-*`·`helm-*`
계열, `_` 접두 내부 타겟은 제안하지 않습니다. 서브프로젝트에서 가져온 interaction은
`as:` 별칭이 있어야 루트 경로가 생기므로 여전히 제안 대상입니다.

**서브프로젝트 충돌과 suggestion 메타데이터**

로컬 interaction 키가 선언한 서브프로젝트 경로와 의도적으로 충돌할 때만
`intentional_shadow: true`로 그 사실을 인정합니다. 예를 들어 아래의 `engine:test`는
`engine` 서브프로젝트의 `test`가 아니라 루트의 리터럴 interaction입니다.

```yaml dva.yml
interaction:
  engine:test:
    runner: local
    command: make test
    intentional_shadow: true

subprojects:
  engine:
    path: engine
```

이 메타데이터는 라우팅을 바꾸지 않습니다. 실제 로컬 리터럴 충돌이 없어지거나 nested
interaction에 붙으면 stale 선언 경고가 납니다. 가져온 child의 선언은 부모 충돌을 인정하지
않으며, 예약어 충돌은 여전히 hard error입니다. 인정된
충돌도 숨겨지지 않습니다: 요약의 shadow count, `--show-ignored`, `--json`의 `suppressed`에
모두 이유와 함께 남습니다.

`suggestion_aliases.makefile`은 실행 별칭을 만드는 기능이 아니라, **실행 가능한 로컬
interaction**이 이미 덮고 있는 문서화된 루트 Makefile target을 validator에 알리는 메타데이터입니다.
가져온 child interaction이나 문서화되지 않은 target에는 쓸 수 없습니다. 한 target을 두 로컬
interaction이 소유한다고 선언하면 hard error입니다.

```yaml dva.yml
interaction:
  check:
    runner: local
    command: go test ./...
    suggestion_aliases:
      makefile: [legacy-check]
```

hard error(스키마 위반, legacy compose 선언, 실행 불가능한 훅 위치, 잘못된
`default_plan` 등)가 하나 있어도 거기서 멈추지 않습니다. 가능한 진단을 끝까지 수행한 뒤
경고를 먼저, hard error를 번호 목록으로 한 번에 출력하고 exit 1로 종료합니다. YAML 자체를
파싱할 수 없는 경우만 즉시 종료합니다. `--json`에서는 `errors[]`에 각 에러가 개별 항목으로
들어갑니다.

스키마 검증 외에 28개 시맨틱 경고를 검사합니다:
- 중복 stack order, 다중 compose 엔트리 분할 권고
- 실행 계획 누락 또는 과도하게 무거운 기본 실행 구성 경고, 다중 plan인데 `default_plan` 미설정
- 미해결 환경변수 (`${MISSING_VAR}`), 비지원 셸 문법 감지
- 깊은 서브커맨드 중첩 (5단계 초과), 도달 불가능 커맨드, 실행 대상이 없는 빈 커맨드
- 정규 섹션 순서 검증
- 참조 무결성: plan `services`가 해당 엔트리의 `runners.compose.services` 맵에 없음,
  어떤 plan도 선택하지 않는 `environments`/`sites`(`${VAR}`로 선택하면 검사 생략),
  아무것도 바꾸지 않는 `entry_overrides`(없는 엔트리, 빈 override, `default_runner`와 같은 runner),
  어떤 mode도 참조하지 않는 최상위 `health_checks`
- 제거된 CLI 참조: description·note·start_hint·command 문자열 속 `dva stack|app|infra|clean|dev`,
  `-M`/`--mode` (docs/43). YAML 주석은 로드 시 사라지므로 검사 대상이 아닙니다. 같은 이름의
  `interaction`을 직접 정의했다면(예: `interaction.clean`) 그 동사는 검사하지 않습니다.

## Configuration (`dva.yml`)

### 기본 구조

```yaml
version: "0.1.44"         # 최소 DVA 버전

env_file:
  - .env

stack:
  core-compose:
    default_runner: compose
    runners:
      compose:
        files: [docker-compose.yml]
        project_name: myproject

plans:
  local-dev:
    environment: dev
    site: local
    entries:
      - name: core-compose
        runner: compose
        services: [postgres, redis]

interaction:
  shell:
    description: "Open shell"
    service: app
    command: /bin/bash
```

### 설정 섹션 레퍼런스

정규 섹션 순서 (validate에서 검증):

| Section | Description |
|---------|-------------|
| `version` | 최소 DVA 버전 |
| `vars` | 글로벌 환경변수 |
| `environment` | 환경변수 체인의 최하위 레이어 — `env_file`보다 먼저 적용되고 이후 덮어써짐 (`environment:` < `env_file` < OS 환경 변수). 복수형 `environments`(환경 프리셋)와는 다른 키 |
| `env_file` | .env 파일 로딩 (엔트리별 `sops_source`로 암호화 출처 선언) |
| `sops` | (루트 전용) sops에 넘길 `.sops.yaml` 선택 — `lookup: nearest\|root` 또는 `config: <경로>`. [어떤 .sops.yaml을 쓰는가](#어떤-sopsyaml을-쓰는가) 참조 |
| `stack` | 재사용 가능한 실행 대상 선언 |
| `plans` | 실제 실행 가능한 이름 |
| `default_plan` | 플랜 이름 미지정 시 적용할 기본 `plans` 엔트리 (여러 plan 중 기본 선택) |
| `tracker` | 이슈 트래커 연동 선언 — [문제를 트래커 항목으로 미리 보기](#문제를-트래커-항목으로-미리-보기-dva-tracker-preview) 참조 |
| `environments` | 환경 프리셋 (`dev/stg/prd`) |
| `sites` | 실행 host 프리셋 (`local/remote/cloud`) |
| `checks` | `dva doctor` 환경 사전조건 체크 |
| `suggestion_ignore` | config suggestion 경고에서 제외할 Makefile/package.json 타겟: legacy 문자열 패턴 또는 이유·범위를 적은 객체 규칙 |
| `suggestions` | suggestion 소스 종류별 on/off (`makefile`, `package_json`) |
| `drift_ignore` | 등록되지 않은 compose 파일 drift 경고에서 제외할 파일 glob 패턴 |
| `health_checks` | 비-compose 서비스 헬스체크 |
| `interaction` | 커맨드 정의 (command, command list, script, script_file, steps, subcommands 등) — 예약어/훅 규칙은 아래 [interaction](#interaction-예약어와-훅) 참조 |
| `provision` | 프로비저닝 프로필 및 스텝 정의 |
| `modules` | `.sb/dva/*.yml` 모듈 분리 — 섹션 단위 권장 방법은 [32-config-modules.md](docs/32-config-modules.md) |
| `subprojects` | 서브프로젝트 참조 (모노레포) |
| `endpoints` | 사용자 노출 URL 정의 |
| `infra` | 공유 인프라 서비스 (git 기반) |
| `ssh` | SSH agent 설정 |
| `devcontainer` | devcontainer 통합 (실험적) |

위 표의 순서가 그대로 canonical order입니다. 아래는 `stack` → `plans` →
`default_plan` → `environments` → `sites`가 나란히 놓인 전체 파일이며, 그대로
`dva config validate`에 넣으면 경고 없이 통과합니다.

```yaml dva.yml
version: "0.1"

vars:
  APP_PORT: "3000"

environment:
  LOG_LEVEL: debug

stack:
  api:
    default_runner: compose
    runners:
      compose:
        files: [docker-compose.yml]

plans:
  dev:
    description: "Local development"
    entries:
      - name: api
    environment: local
    site: laptop

default_plan: dev

environments:
  local:
    environment:
      LOG_LEVEL: debug

sites:
  laptop:
    vars:
      APP_PORT: "3001"
```

이 예시가 실제로 통과하는지는 확인한 것입니다. 이전 판의 예시는 순서만 보여주려고
`modes:`를 넣었지만 v0.5.0 이후 소스에서는 이 키가 거부됩니다 — 순서를 설명하는 예시가 그 자리에서 경고를 내면 읽는 쪽은
어느 쪽을 따라야 할지 알 수 없습니다.

예시를 옮겨 쓸 때 걸리는 곳들: `entries`는 `- name: api` 형태의 맵 목록이라
`entries: [api]`처럼 문자열을 넣으면 `cannot unmarshal !!str`로 거부됩니다.
`runners.compose`는 `file:` 단수가 아니라 `files:` 배열이고, `runners`를 쓰면
`default_runner`가 함께 있어야 합니다(없으면 `stack.api: Must not validate the
schema (not)`). `version:`은 `"1"`이 아니라 `"0.1"`처럼 실재하는 버전이어야 합니다.

순서가 어긋나도 에러는 아니고 `dva config validate`가 advisory 경고만 냅니다
(`section order: found [...] but canonical order is [...]; consider reordering`).

### stack (선언 저장소)

`stack:`은 logical unit 선언 모음입니다.
직접 실행 대상이 아니라 `plans.entries[].name`에서 참조됩니다.

```yaml
stack:
  core-compose:
    description: infra bundle
    default_runner: compose
    runners:
      compose:
        files: [docker-compose.yml, docker-compose.dev.yml]

  api:
    description: backend api
    default_runner: native
    runners:
      native:
        dir: apps/api
        run: go run ./cmd/api
      docker:
        image: myorg/api:dev
        run: docker run --rm myorg/api:dev
      helm:
        chart: ./charts/api
        release: api
        namespace: default
```

핵심 규칙:

- 하나의 `stack` 엔트리는 multi-runner logical unit이 될 수 있음
- `default_runner`는 기본 실행 백엔드
- 실제 실행 runner는 plan/site에서 override 가능
- 정의되지 않은 runner 선택은 validation error

지원 가능한 runner 예:

| Tier | Plugins |
|------|---------|
| Core | `compose`, `kubectl`, `helm`, `process`, `script`, `docker` |
| Extended | `kustomize`, `tilt`, `skaffold`, `podman-compose`, `vagrant` |
| Niche | `sam`, `serverless`, `multipass` |

#### optional (미체크아웃 디렉토리 허용)

`optional: true`인 엔트리는 선언된 디렉토리가 없으면 plan 해석 단계에서 **그 엔트리만**
건너뜁니다. plan 전체가 실패하지 않습니다. 아직 체크아웃하지 않은 subproject를 참조하는
엔트리에 씁니다.

```yaml dva.yml
version: "0.1"

stack:
  vendor-api:
    optional: true          # vendor/api 가 없으면 이 엔트리만 빠진다
    default_runner: native
    runners:
      native:
        dir: vendor/api
        run: go run ./cmd/api

plans:
  dev:
    entries:
      - name: vendor-api
```

검사 대상 디렉토리는 다음 순서로 찾습니다.

1. **plan이 선택한 러너**의 `dir`
2. 그 러너가 `dir`를 갖지 않으면 `source.path`

엔트리가 러너를 여러 개 선언했더라도 판정 근거는 **실제로 실행될 러너 하나**입니다.
`runners.native`(`dir` 있음)와 `runners.compose`(`dir` 없음)를 함께 선언하고 plan이
compose를 고르면, native의 디렉토리가 없더라도 엔트리는 **유지**됩니다 — compose 실행
경로가 열어 볼 일이 없는 디렉토리이기 때문입니다. 같은 엔트리를 plan이 native로 고르면
그때는 건너뜁니다.

어느 쪽도 디렉토리를 주지 않는 엔트리는 **검사할 대상이 없으므로 유지**됩니다 — 무관한
경로를 근거로 건너뛰지 않습니다. 상대 경로는 해당 엔트리를 소유한 설정 파일의 디렉토리를
기준으로 해석합니다.

**관용 범위**: `optional: true`가 봐주는 것은 **체크아웃되지 않은 디렉토리**뿐입니다.
선언 자체가 깨진 엔트리 — 존재하지 않는 러너 이름, 해석되지 않는 러너 — 는 `optional`을
달아도 조용히 빠지지 않고 **plan 전체를 실패시킵니다**. 없는 디렉토리는 이 필드가 존재하는
이유지만, 해석되지 않는 선언은 오타이고, 오타를 조용히 떨어뜨리면 영원히 드러나지 않습니다.

**범위 제한**: `dir`를 갖는 러너는 `native`, `process`, `kustomize`, `tilt`, `vagrant`,
`serverless`입니다. `compose`, `docker`, `helm`, `script`, `kubectl` 등은 디렉토리가 아니라
파일로 대상을 지정하므로, 이들 중 하나가 선택되고 `source.path`도 없으면 `optional: true`를
달아도 **건너뛸 근거가 없어 항상 유지**됩니다.

건너뛴 엔트리는 실행 경로에서 경고로 표시됩니다. `--dry-run` 여부와 무관하며, plan을
해석하는 모든 동사 — `up`/`down`/`stop`/`restart`/`build`/`status`/`logs`와 composition
동사 — 에 동일하게 적용됩니다.

```
warning: entry: vendor-api (optional) — skipped, directory "/path/to/vendor/api" not found
```

경고는 **해석 직후, 그 동사가 거절 판단을 내리기 전에** 나옵니다. 그래서 환경 입력이
불완전해 실행이 거절되는 plan도 건너뛴 엔트리를 함께 보여줍니다 — 거절된 실행이야말로
사용자가 원인을 찾아야 하는 실행이기 때문입니다.

composition plan은 자식 plan에서 건너뛴 엔트리를 대신 보고하며, 이때는 출처 자식 plan
이름을 붙입니다. 여러 자식이 같은 이름의 optional 엔트리를 건너뛰어도 어느 쪽인지
구분됩니다.

```
warning: [child: dev] entry: vendor-api (optional) — skipped, directory "/path/to/vendor/api" not found
```

composition 동사는 예외 없이 이 형태를 씁니다. `dva build <composition>`과
`dva logs <composition>`처럼 자식을 순회하는 동사도 **순회 전에 한 번** 모든 자식의
경고를 냅니다 — 플래그가 거절되거나 앞선 자식이 실패해 순회가 끝까지 가지 못해도
경고는 이미 나와 있습니다.

같은 줄이 `--dry-run`의 해석 트레이스에도 남으므로, 전체 해석 과정을 함께 보려면
`dva up <plan> --dry-run`을 씁니다.

#### primary (다중 compose 엔트리의 명시적 대표)

compose 엔트리가 둘 이상일 때 `provision`의 `compose_up`과 `service:`를 지정한 interaction이
어느 compose 파일 세트를 쓸지는 **암묵 결정**됩니다 — stack 엔트리의 `order` 값이 있으면
그 순, 없거나 같으면 이름순으로 첫 번째 엔트리입니다. `primary: true`는 그 선택을
명시합니다.

```yaml dva.yml
version: "0.1"

stack:
  app-compose:
    primary: true           # 이름순으로는 뒤지만 이 엔트리가 대표
    default_runner: compose
    runners:
      compose:
        files: [compose.app.yml]
  infra-compose:
    default_runner: compose
    runners:
      compose:
        files: [compose.infra.yml]

plans:
  app:
    entries:
      - name: app-compose
  infra:
    entries:
      - name: infra-compose

default_plan: app
```

둘 이상에 `primary: true`를 달면 validation warning이 뜨고 **이름순 첫 번째**가 쓰입니다.
`primary`를 아무 데도 달지 않으면 위의 `order`/이름순 추론이 그대로 적용됩니다. 다만 그
추론이 읽는 stack 엔트리의 `order`는 plan 경로에서 더 이상 실행 순서로 쓰이지 않는
deprecated 필드이므로(`plans.*.entries[].order`가 정본), compose 엔트리가 둘 이상이면
`order`에 기대지 말고 `primary: true`를 명시하는 쪽이 맞습니다.

#### runners.native.post_build

`build`가 성공한 뒤 **같은 디렉토리·같은 환경변수**로 실행되는 후속 명령입니다. 빌드
산출물 복사처럼 "빌드의 일부지만 빌드 명령 밖"인 단계를 담습니다.

```yaml dva.yml
version: "0.1"

stack:
  api:
    default_runner: native
    runners:
      native:
        dir: apps/api
        build: go build -o bin/api ./cmd/api
        post_build: cp bin/api ../../dist/api
        run: ./bin/api

plans:
  dev:
    entries:
      - name: api
```

- `build`가 실패하면 `post_build`는 **실행되지 않습니다**.
- `post_build`가 실패하면 `dva build`가 실패합니다 (`post-build failed: ...`).
- `--dry-run`은 build 줄에 이어 post-build 줄을 함께 미리 보여줍니다.

### stack.source (외부 스택 소싱)

stack 엔트리는 `source:`로 **외부 소유 스택**(다른 repo나 로컬 디렉토리에 정의된
compose 스택)을 가져와 실행합니다. 소싱과 실행을 분리해, 정의는 외부 도구가
소유하고 DVA는 fetch와 수명 주기만 조정합니다.

```yaml
stack:
  postgres:
    default_runner: compose
    source:
      git: https://example.com/shared-infra.git
      ref: v1.2.0                    # 재현성 위해 SHA/tag 권장
    runners:
      compose:
        files: [docker-compose.yml]  # source 디렉토리 기준 (생략 시 자동 탐색)

  local-infra:
    default_runner: compose
    source:
      path: ../shared-infra          # 로컬 디렉토리 참조 (fetch 없음)
```

핵심 규칙:

- `git`과 `path`는 상호 배타 — 정확히 하나만 지정.
- git 소스는 `dva up` 시 **없을 때만 clone**하며 자동 pull하지 않습니다(재현성).
  갱신하려면 캐시 디렉토리(`.sb/dva/sources/<name>/`)를 지우고 다시 실행합니다 —
  전용 갱신 명령(`dva infra update`)은 제거됐습니다.
- 소싱된 엔트리의 `runners.compose.files`와 실행 작업 디렉토리(`.env`,
  build context, 볼륨)는 **source 디렉토리 기준**으로 해석됩니다.
- git 캐시 위치: `.sb/dva/sources/<name>/`.

**`infra:` 마이그레이션** — 구 top-level `infra:` 맵은 deprecated입니다. 로드 시
`source:` 기반 stack 엔트리(태그 `infra`)로 자동 변환되며 경고를 출력합니다. 변환된
엔트리는 다른 stack 엔트리와 동일하게 plan에서 선택합니다 (`--tag infra`로도 필터 가능).
새 설정은 `stack.<name>.source`를 직접 사용하세요.

### stack.tunnel (원격 접속 선행조건)

kubectl/helm 엔트리가 Cloudflare Access 뒤의 원격 클러스터를 대상으로 할 때
`tunnel:`은 "엔트리를 실행하기 **전에** 충족되어야 하는 접속 조건"을 선언합니다
(설계: docs/68). compose/process 등 다른 플러그인 엔트리에 붙이면 설정 검증이
거부합니다.

```yaml
stack:
  remote-app:
    runners:
      kubectl: { namespace: myapp-dev, manifests: [k8s/web.yaml] }
    tunnel:
      provider: cloudflared
      hostname: dev-app.example.com
      local: 127.0.0.1:16443
      auth: service-token          # 기본값: interactive
      service_token_env:
        id: TUN_CF_ID
        secret: TUN_CF_SECRET
      ready_timeout: 30s           # 기본값: 30s
```

동작:

- **인증 먼저, TCP 나중** — `dva up/down/stop/restart/status`가 엔트리를 실행하기
  전에 인증 조건을 확인하고 cloudflared를 띄운 뒤, `local`이 연결을 받을 때까지
  폴링합니다.
- `auth: interactive`(기본) — 캐시된 Access 토큰을 먼저 시도하고, 없으면 TTY가
  붙어 있을 때만 `cloudflared access login`을 포그라운드로 실행합니다. TTY가
  없으면(CI, 에이전트) 명령까지 안내하는 오류로 실패합니다.
- `auth: service-token` — `service_token_env`가 이름을 선언한 OS 환경변수가
  둘 다 설정돼 있어야 합니다. 값은 자식 프로세스 환경으로만 흐르고 출력·로그에
  절대 나오지 않습니다.
- **포트 충돌은 실패** — `local`이 이미 리슨 중이면 그 소유자를 알 수 없으므로
  재사용하지 않고 실패합니다. 같은 명령 안에서 (provider, hostname, local)이
  같은 선언은 터널 하나를 공유합니다.
- **소유 정리** — 명령이 끝나면 DVA가 시작한 cloudflared 프로세스만 종료합니다.
  사람이 띄워둔 터널은 건드리지 않습니다.
- `dva doctor`는 tunnel 선언마다 cloudflared 설치 여부와 인증 상태
  (interactive: 토큰 유무 / service-token: 환경변수 설정 여부, 값 없이)를
  보고합니다.

완전한 예시: [examples/tunnel-remote.yml](examples/tunnel-remote.yml).

### plans

`plans`는 실제 실행 가능한 이름입니다.

```yaml
plans:
  local-dev:
    environment: dev
    site: local
    endpoint_tags: [app]
    vars:
      LOG_LEVEL: debug
    entries:
      - name: core-compose
        runner: compose
        order: 10
        services: [postgres, redis]
      - name: api
        runner: native
        order: 20
        depends_on: [core-compose]
```

`dva up local-dev`처럼 직접 실행합니다.

성공한 `up`은 설정된 endpoint를 출력합니다. `endpoint_tags`를 생략하거나 빈 배열로
두면 모든 endpoint를 표시하고, 값을 지정하면 tag가 하나라도 일치하는 endpoint만
표시합니다. `--dry-run`과 실패한 startup은 endpoint 연결 정보를 출력하지 않습니다.

#### plan alias / extends (TASK-307)

플랜 선언 중복을 줄이기 위해 두 가지 수단을 제공합니다.

**alias (별칭)** — 다른 플랜을 그대로 가리키는 별칭입니다.

```yaml
plans:
  local-dev:
    environment: dev
    site: local
    entries:
      - name: core-compose
        runner: compose
        order: 10
        services: [postgres, redis]

  hybrid:
    alias: local-dev
    description: "Alias for local-dev (legacy name)"
```

- `alias`는 `description`을 제외한 다른 필드(`environment`, `site`, `entries`, `vars` 등)와 공존할 수 없습니다.
- `dva ls`와 `dva show`는 `hybrid → local-dev` 형태로 관계를 표시합니다.
- `default_plan`은 별칭 이름을 가리킬 수 있으며, `dva show`는 대상 이름도 함께 표기합니다.
- 체인(별칭의 별칭), 자기 참조, 미정의 참조는 검증 에러입니다.

**extends (단일 부모 상속)** — 부모 플랜을 기반으로 필드를 덮어씁니다.

```yaml
plans:
  local-infra:
    environment: dev
    site: local
    entries:
      - name: core-compose
        runner: compose
        order: 10
        services: [postgres, redis]

  infra-full:
    extends: local-infra
    description: "Extended with monitoring"
    entries:
      - name: core-compose
        runner: compose
        order: 10
        services: [postgres, redis, minio, grafana]
```

- 병합 규칙: 스칼라 필드(`description`, `environment`, `site`, `endpoint_tags`)는 자식이 우선, `vars`는 키 병합, `entries`는 `name`으로 매칭해 같은 이름은 자식이 통째로 교체(서비스 합집합 아님), 새 이름은 추가.
- 단일 부모만 가능, 깊이 제한 3단계, 순환/미정의 참조는 hard error.
- `composes:` 플랜은 `extends` 불가. `alias`와 `extends`는 동시 사용 불가.

**YAML Anchor/merge-key 한계** — `yaml.v3`의 `&anchor`/`<<:`를 써도 오늘 부분 복제는 가능합니다. 단, `dva config migrate`/`init` 같은 line-edit 도구는 앵커를 보존하지 못하므로, 앵커 기반 설정은 마이그레이션 후 앵커가 풀린 상태로 저장됩니다. 앵커를 쓰려면 도구로 수정하지 않고 직접 편집해야 합니다.

### default_mode

v0.5.0 이후 소스는 `modes`·`default_mode`·`--mode/-M`를 거부합니다. 이 항목은 구버전
설정의 이관 안내입니다. `dva config migrate` preview를 확인하고, 완전히 변환된 결과만
`--write`로 적용하세요. 기본 실행 대상은 `default_plan`으로 선언합니다.

### default_plan

`default_plan`은 플랜 이름 없이 `dva up/down/stop/restart/build/logs/status`를 실행할 때
적용할 `plans` 엔트리를 선택합니다.

```yaml
default_plan: dev

plans:
  dev:     { entries: [ { name: frontend-dev,     runner: process } ] }
  preview: { entries: [ { name: frontend-preview, runner: process } ] }
```

- `plans`가 정확히 1개면 그 플랜이 자동으로 기본값입니다. `default_plan`은 **여러 plan 중** 기본을 고를 때 씁니다.
- 완전히 인자 없는 action 명령은 다중 plan에 기본값이 없으면 plan 이름을 요구하지만,
  `status`는 이 경우 워크스페이스 전체를 조회합니다.
- `plans`에 없는 이름을 지정하면 검증 에러입니다 (`dva config validate`).
- 무엇을 기본으로 둘지는 프로젝트 정책입니다 (예: devbox 로컬은 `dev`). DVA는 선택지를 표현할 뿐 기본을 강제하지 않습니다.

### environments / sites

```yaml
environments:
  dev:
    environment:
      APP_ENV: dev
      LOG_LEVEL: debug

sites:
  local:
    vars:
      DVA_SITE: local
    entry_overrides:
      api:
        runner: native
```

`vars` 우선순위 (낮음 → 높음) — plan 실행 경로(`dva up <plan>`) 기준:

```text
env_file < global vars < environment vars < site vars < plan vars < CLI vars < OS 환경 변수
```

여기서 `environment vars`는 `environments.<name>.environment`를 뜻하며, 최상위
`environment:` 블록과는 다릅니다. 최상위 `environment:`는 `dva run` 경로에서
`env_file`보다 **먼저** 적용되어 덮어써집니다 (`environment:` < `env_file` < OS).

OS 환경 변수가 가장 높은 우선순위입니다. 같은 키가 OS에 설정되어 있으면
`dva.yml`의 어떤 레이어(`--var` 포함)도 그 값을 덮어쓰지 못합니다.

#### 환경 입력이 불완전할 때

선언한 `env_file`을 읽을 수 없으면 — required 파일이 없거나, 읽기가 실패하거나, dotenv
문법이 아닌 줄이 있으면 — DVA는 **그 소유자의 env_file에서 온 값을 하나도 적용하지
않습니다**. 앞선 파일이 성공했더라도 마찬가지입니다. 절반만 채워진 환경은 다른
project name이나 다른 cluster를 가리킬 수 있고, 그 상태로 실행·정리하는 것이 멈추는
것보다 위험하기 때문입니다.

진단은 선언한 경로와 아래 이유만 출력합니다. 키, 값, 파일 내용, 그리고 실패
직전까지 몇 개가 병합됐는지는 어떤 출력에도 나오지 않습니다.

```text
environment inputs are incomplete
  - .env: missing required file
  - config/app.env: cannot read file
  - .env.local: invalid dotenv syntax at line 12
  - .env.${DEPLOY_ENV}: unresolved variable reference ${DEPLOY_ENV} in path
```

명령별 동작:

| 분류 | 명령 | 동작 |
|---|---|---|
| 실행/변경 | `up`, `restart`, `build`, `run`, `provision`, `compose`, `ktl`, `ssh up` | hook·health check·백엔드를 **시작하기 전에** exit 1. `provision`은 profile을 소유한 설정의 `env_file`만 보므로, child 소유 profile은 root 실패로 멈추지 않습니다 |
| 정리 | `down`, `stop` | 같음. 잘못된 환경으로 해석한 리소스를 지울 수 있으므로 예외를 두지 않습니다 |
| 관찰 | `status`, `logs` | 자식 프로세스를 실행하지 않고, 조회하지 않았음을 명시한 부분 결과를 출력한 뒤 exit 1 |
| 진단 | `doctor` | 독립적인 체크는 끝까지 수행. 기본 exit 0, `--strict`에서 exit 1 |
| 구조 검증 | `validate`, `config validate` | env 파일을 **열지 않습니다**. 스키마·의미 검사는 그대로 수행 |
| env 비의존 | `ssh down`, `ssh status`, 설정 조회 계열 | 영향 없음 |

`status`의 부분 결과는 설정 메타데이터는 유지하고 런타임에서 온 항목만 생략합니다.
`--json`은 문서 하나만 출력하며, `runtime.queried: false`가 "결과가 비었다"와 "묻지
않았다"를 구분해 줍니다.

```bash
dva status --json
```

```json
{
  "target": "stack",
  "environment": {
    "state": "partial",
    "failures": [{"file": ".env", "required": true, "kind": "missing_required"}]
  },
  "runtime": {"queried": false, "reason": "environment_incomplete"},
  "error": {"message": "environment inputs are incomplete", "exit_code": 1}
}
```

소유자는 선언한 config 단위입니다. root의 `env_file` 실패는 `subprojects:`로 가져온
plan·interaction·provision을 막지 않고, 반대로 child의 실패도 root 경로를 막지
않습니다. 각 경로는 자기 소유자의 판정만 사용합니다.

#### env_file 경로의 변수

`env_file` 경로는 열기 전에 `$VAR`, `${VAR}`, `${VAR:-default}`, `${VAR-default}`를 확장합니다. 범위는 `vars`,
`environment:`, OS 환경 변수입니다. 다른 `env_file`의 값과 plan의 `environments:` 프로필은
env_file보다 늦게 적용되므로 범위 밖입니다.

```yaml
env_file:
  - .env.${DEPLOY_ENV:-development}   # 확장된 경로를 엽니다
```

참조를 해석할 수 없으면 **`required`와 무관하게 오류**입니다. 환경 입력이 불완전한 경우로
취급되어 위 표대로 실행·정리·관찰 명령이 멈추고 어떤 env_file 값도 적용되지 않습니다.
이유는 `unresolved variable reference ${X} in path`, JSON `kind`는 `unresolved_path`입니다.
확장기가 지원하지 않는 문법(`${A:?x}`, `${A:+x}`), 변수 값에 든 `${`, 디렉터리(`.`, `/`)로
확장되는 경로, 맨 앞 변수가 비어 절대 경로가 되는 `${E}/.env`, `${PREFIX}/etc/app/.env`도 같은 오류입니다.
값의 `${`는 `required: false` 항목에서도 건너뛰지 않습니다. 빈 변수 판정은 선언한 경로 문자열 기준이라,
`vars`나 `environment:`에서 이미 `/conf`로 펼쳐진 값은 잡지 못합니다. `..`처럼 존재하는 다른
디렉터리로 확장되는 경로는 `unresolved_path`가 아니라 열 때 `inaccessible`로 실패하며,
`dva validate`는 이를 미리 경고하지 않습니다.
`dva doctor`는 항목을 표시하고(`--strict`에서 exit 1), `dva validate`는 파일을 열지 않고
경고로 미리 알립니다(`--strict`에서 실패). 진단의 경로는 선언한 문자열 그대로입니다.

로드한 값에 남은 `${X}`는 런타임에서 그대로 전달됩니다. `dva doctor`가 파일별 개수만
`--strict`에서 보고하고 실패하며, 키와 값은 출력하지 않습니다. `pa$word`처럼 `$`가 든 값도
참조로 집계될 수 있습니다. `validate`는 env 파일을
열지 않으므로 이 경우를 검사하지 않습니다. `sops_source` 자체는 보간하지 않는 literal
선언입니다. 최신 소스의 평문 bridge 경로는 [아래 selector 규칙](#암호화된-소스-브리지-dva-config-env)을 따릅니다.

> **마이그레이션**: 이전 버전은 위 상황에서 `WARN: env_file: ...`을 출력하고 계속
> 실행했습니다. dotenv 문법이 아닌 줄을 조용히 무시하던 파일은 이제 명시적 오류이므로
> 해당 줄을 고쳐야 합니다. 선택 파일 부재, 정상 경로의 우선순위, 설정 조회 계열
> 명령의 동작은 그대로입니다.

#### 암호화된 소스 브리지 (`dva config env`)

`env_file` 엔트리에 `sops_source`를 선언하면, 그 평문 파일이 **어느 암호화 파일에서
나오는지**를 dva.yml이 기록합니다.

```yaml
env_file:
  - path: .env            # 로드되는 평문 파일 (git ignore 대상)
    sops_source: .env.enc # 그 평문을 만들어내는 sops 암호화 파일 (커밋 대상)
    required: true
```

`sops_source`는 **선언일 뿐 로딩에 관여하지 않습니다**. 설정을 읽을 때 DVA는 이 필드를
쳐다보지도 않습니다 — 로드되는 것은 언제나 `path`뿐이고, 선언 순서, `required` 의미,
우선순위, `dva config show` 출력은 이 필드가 있든 없든 완전히 동일합니다. 즉 기존
`env_file` 동작에 대한 변경이 아니라, 평문 옆에 출처를 적어두는 메타데이터입니다.

그래서 이 선언이 빠져도 `up`/`run`은 멀쩡히 돌고, `dva config env`를 처음 쓸 때에야
`no_encrypted_env_entry`로 거절됩니다. 설정 루트에 `.sops.yaml`, `*.enc`, `*.sops.*`
파일이나 `secrets.sources.*.sops`가 있는데 선언이 없으면 `dva doctor`가 advisory 행으로
알려주고, 거절 메시지도 감지한 파일을 넣은 선언 예시를 함께 보여줍니다.

##### 명시적 커맨드

| Command | 하는 일 |
|---------|---------|
| `dva config env edit [TARGET]` | `sops_source`를 sops 편집 세션으로 엽니다. 평문 target은 만들지도 읽지도 않습니다 |
| `dva config env unseal [TARGET]` | `sops_source`를 복호화해 평문 target을 씁니다 |
| `dva config env reseal [TARGET]` | 기존 `sops_source`를 현재 creation rule로 다시 암호화합니다. 평문 target은 읽지도 쓰지도 않습니다 |

```bash
dva config env unseal                 # sops_source를 선언한 엔트리가 하나일 때
dva config env unseal .env.staging    # 여러 개일 때는 엔트리의 path를 그대로 지정
dva config env unseal --force         # 이미 있는 평문 target을 교체
dva config env edit                   # 암호화 소스 편집 (target은 그대로 stale)
dva config env reseal                 # 기존 암호화 소스를 현재 키로 다시 암호화
```

`[TARGET]`은 dva.yml에 적힌 `path` 문자열 그대로입니다. `sops_source`를 선언한 엔트리가
여럿이면 생략할 수 없습니다 — 하나를 골라 추측하지 않고 에러로 멈춥니다.
`unseal`·`seal`은 선택 뒤 평문 파일 경로를 위의 env_file 범위로
해석하고, 해석 결과에 경로·symlink·Git(unseal) 검사를 적용합니다. 다른 env_file 값은
이 해석에 사용하지 않습니다. `$`·공백 등이 든 selector는 셸에서 인용해 선언 그대로 전달하세요.
출력과 진단에는 보간 값을 넣지 않습니다. `sops_source`는 계속 literal이며, 평문 target을
읽거나 쓰지 않는 `edit`·`reseal`·`show`의 source-only 동작은 유지합니다.

##### 복호화는 언제나 사용자가 시킬 때만

- **lifecycle 커맨드는 복호화하지 않습니다.** `dva up`, `dva run`, `dva down`의 로딩은
  `sops_source`에 영향받지 않습니다. `dva up`·`restart`는 경고에만 이 값을 읽습니다. 평문 target이 없으면 그것은 `env_file`이 없는 상황일
  뿐이고, 위 [환경 입력이 불완전할 때](#환경-입력이-불완전할-때) 규칙이 그대로
  적용됩니다. 다만 유효한 실행 대상의 `dva up`·`restart`는 경고를, `dva doctor`는 실패 행을 냅니다. 그래서
  `dva doctor --strict`는 이 경우 0이 아닌 코드로 끝납니다. doctor는 루트와
  직접 선언된 child의 암호화 env target을 검사합니다. child의 modules·override와 자체 환경
  범위를 사용하며, child 설정을 읽을 수 없으면 검사 불가 행을 냅니다. 이 행들도 기본 모드에서는
  안내이며 `--strict`에서 실패합니다. 손자 프로젝트와 child의 backend·사용자 doctor 명령은
  실행하지 않습니다. 필요한 복호화는
  `dva config env unseal`을 직접 실행해야 합니다.
- **복호화된 값을 stdout에 출력하는 커맨드는 없습니다.** `unseal`이 쓰는 곳은 0600
  권한의 target 파일 하나뿐이고, sops가 만들어낸 평문은 DVA의 버퍼를 거치지 않고 그
  파일의 파일 디스크립터로 직접 들어갑니다. `dva config show`도 값이 아니라 선언을
  출력합니다.
- **DVA는 키를 소유하지 않습니다.** age/KMS 키 해석은 전적으로 sops가 하며, DVA는
  암호화 파일을 만들어주지도 않습니다. 최초 `.env.enc`는 `sops encrypt`로 직접
  만듭니다.

##### 어떤 .sops.yaml을 쓰는가

sops는 혼자 실행되면 `.sops.yaml`을 **작업 디렉토리에서 위로** 찾습니다. 암호화 파일의
위치가 아닙니다. DVA도 dva.yml을 작업 디렉토리에서 위로 찾기 때문에, 그대로 두면 같은
`reseal`이 어느 하위 디렉토리에서 입력했느냐에 따라 다른 creation rule(다른 키)로 다시
암호화합니다. 그래서 `config env`의 모든 동사와 `dva secret edit/reseal/push`는 규칙 파일을 DVA가
직접 고르고 sops에 `--config`로 넘깁니다. 작업 디렉토리는 결과에 영향이 없습니다.

| 설정 | 고르는 파일 |
|------|-------------|
| 생략, 또는 `sops: {lookup: nearest}` | 암호화 파일의 디렉토리에서 설정 루트까지 올라가며 처음 만나는 `.sops.yaml` |
| `sops: {lookup: root}` | 설정 루트의 `.sops.yaml`만. 하위 디렉토리의 `.sops.yaml`은 무시 |
| `sops: {config: ops/sops.yaml}` | 지정한 파일 하나 (설정 루트 기준 상대 경로) |

```yaml
sops:
  lookup: root            # 또는 config: ops/sops.yaml (둘은 함께 쓸 수 없음)
```

- 설정 루트 **위**의 `.sops.yaml`과 `SOPS_CONFIG` 환경 변수는 적용되지 않습니다. 둘 다
  이 프로젝트가 선언한 것이 아니기 때문입니다.
- 이름은 `.sops.yaml`만 찾습니다. sops 3.x는 `.sops.yml`을 경고와 함께 무시합니다.
- 규칙 파일이 심볼릭 링크면 따라가지 않고 거절합니다.
- `sops:`는 루트 dva.yml에만 둘 수 있습니다. 모듈이나 `dva.override.yml`에 있으면 로딩이
  실패합니다 — 프로젝트의 비밀을 어떤 키로 암호화할지를 루트가 보여주지 않는 파일이
  바꾸게 두지 않기 위해서입니다.
- 적용되는 규칙 파일이 없을 때: 다시 암호화하는 `reseal`·`seal`은 sops를 실행하기 전에
  거절합니다 (`config env`에서는 `sops_creation_rule_missing`). `unseal`·`show`·`edit`·`secret push`는
  기존 파일 메타데이터의 키를 쓰므로 `--config` 없이 진행합니다. 단 `config:`로 지정한
  파일이 없으면 이는 dva.yml 오류이므로 어느 동사든 거절합니다.

##### 쓰기 전에 확인하는 것

`unseal`은 복호화하기 **전에** 아래를 순서대로 검사하고, 하나라도 걸리면 sops를 아예
실행하지 않습니다. 거절당할 쓰기 때문에 복호화가 일어나는 일은 없습니다.

- **플랫폼**: linux와 darwin에서만 동작합니다. 그 외에서는 fail-closed로 거절합니다.
- **경로**: `path`와 `sops_source` 모두 상대 경로여야 하고, dva.yml이 있는 디렉토리
  밖으로 나갈 수 없습니다. 경로를 이루는 어떤 요소도 심볼릭 링크일 수 없습니다 —
  target 자신도, 그 부모 디렉토리도 마찬가지입니다.
- **Git**: 평문 target이 git에 **추적 중이면 거절**합니다. 추적되지 않지만
  `.gitignore`에도 없으면 역시 거절합니다 — 다음 `git add .`로 커밋될 파일이기
  때문입니다. `.gitignore`에 있으면 진행합니다. 저장소 밖이면 진행하되 stderr로
  알립니다.
- **기존 파일**: 평문 target이 이미 있으면 `--force` 없이는 덮어쓰지 않습니다.
  `--force`는 이 경우 **하나만** 해제하며, 위의 git·심볼릭 링크·경로·플랫폼 가드는
  통과시키지 않습니다.

##### 실패했을 때

쓰기는 원자적입니다. **target 파일이 있는 바로 그 디렉토리**에 0600 임시 파일을 만들어
sops 출력을 받고, dotenv로 파싱되는지 검증한 뒤에야 같은 디렉토리 안에서 target 자리로
rename합니다. 그래서 **어떤 실패든 기존 target은 바이트 단위로 그대로**이고, 성공이든
실패든 임시 파일은 남지 않습니다.

`env_file`이 `sub/.env`처럼 하위 디렉토리를 가리키면 그 디렉토리를 preflight에서 열어
rename까지 붙잡고 있습니다. 검사가 끝난 뒤 `sub`가 다른 디렉토리나 심볼릭 링크로 바뀌면
**쓰지 않고 거절**합니다 — git·심볼릭 링크 가드가 답한 대상과 실제로 바이트가 떨어질
위치가 달라지기 때문입니다.

- 실패는 모두 exit 1입니다. sops 자신의 종료 코드(키 실패 시 128, 편집 취소 시 200)는
  그대로 전달되지 않습니다.
- `--json`을 쓰면 실패 문서에 `error.code`가 함께 나옵니다 (`decrypt_failed`,
  `target_tracked`, `sops_not_found` 등). 문구가 아니라 이 값으로 분기하세요.
- 프로세스가 SIGKILL이나 전원 차단으로 죽어 `<target>.dva-env-*.tmp`가 남은 경우, 다음
  `unseal` 실행이 **1시간 이상 지난** 자기 소유 임시 파일만 골라 정리합니다. 그보다
  빨리 치우고 싶으면 해당 파일을 직접 지우면 됩니다. target은 어차피 손상되지 않았으므로
  별도의 복구 커맨드는 없습니다. 임시 파일 이름이 target 이름으로 시작하는 이유도
  이것입니다 — `.gitignore`가 `.env*`처럼 glob으로 적혀 있으면 남은 임시 파일도 같은
  규칙에 걸립니다. 정확한 이름 하나만 무시하도록 적었다면 걸리지 않으니, 그 경우
  `.env*` 형태로 넓혀 두는 편이 안전합니다.

##### dotenv 인용 주의

sops와 DVA는 dotenv 한 줄을 조금 다르게 읽습니다. sops는 `API_TOKEN=tok-123 # comment`를
값 전체로 보존하지만, DVA의 `env_file` 파서는 따옴표 없는 값에서 ` #` 앞까지만 값으로
취급합니다. 값에 ` #`가 들어간다면 암호화 소스에서 **따옴표로 감싸세요**.

```dotenv
API_TOKEN="tok-123 # 이 부분까지 값"
```

##### 게이트된 seal/show

`edit`/`unseal`과 달리 `seal`/`show`는 기본적으로 꺼져 있습니다. dva.yml에
`env_bridge:`를 선언하고 각 커맨드를 명시적으로 켜야만 동작합니다.

```yaml
version: "0.1.48"       # env_bridge는 이 버전 이상을 요구합니다
env_bridge:
  allow_seal: true       # dva config env seal 허용
  allow_show: true       # dva config env show 허용
env_file:
  - {path: .env, sops_source: .env.enc}
```

`env_bridge:`는 **루트 dva.yml에서만** 유효합니다. 선언 위치에 따라 결과가 다릅니다:

- **루트 dva.yml**: 유효합니다 — 위 예시처럼 선언합니다.
- **module (`.sb/dva/<mod>.yml`) 또는 `dva.override.yml`**: 로드 자체가
  `env_bridge_origin_not_root` 에러로 즉시 실패합니다. 이 둘은 무시되는 게 아니라
  거절됩니다.
- **subproject**: 조용히 무시됩니다 — 부모의 게이트를 켜지도, 로드를 실패시키지도
  않습니다.

게이트가 꺼진 채로 커맨드를 실행하면 sops를 아예 호출하지 않고
`seal_not_enabled`/`show_not_enabled`로 즉시 거절합니다.

| Command | 하는 일 |
|---------|---------|
| `dva config env seal [TARGET] [--yes]` | 평문 target을 읽어 `sops_source` 자리에 **새로** 암호화합니다. 이미 있는 `sops_source`를 덮어쓰거나 병합하지 않습니다 — 생성 전용입니다 |
| `dva config env show [TARGET]` | `sops_source`를 복호화해 **제어 터미널에만** 씁니다 |

```bash
dva config env seal            # 확인 프롬프트에 키 이름을 보여주고 y/N로 진행
dva config env seal --yes      # 이미 검토했다는 명시적 선언 — 프롬프트 생략
dva config env show            # 복호화 결과를 터미널에 표시
```

- **`seal`은 암호화되는 키 이름을 보여주고 확인을 받습니다.** `--yes`는 우회 플래그가
  아니라 "이미 검토했다"는 명시적 선언입니다 — 값 자체를 노출하지도, 게이트가 주지
  않은 권한을 열지도 않습니다.
- **`show`는 값을 stdout/stderr/`--json`으로 절대 출력하지 않습니다.** 복호화된 내용은
  `/dev/tty`로만 나갑니다. 제어 터미널이 없으면(파이프, CI, 스크립트 등) sops를
  호출하지도 않고 거절합니다.
- **`--json`은 `seal`/`show` 둘 다 지원하지 않습니다.** 평문이 관련된 자동화 출력
  경로 자체를 만들지 않기 위한 설계이며, `--json`을 붙이면 게이트 통과 여부와
  무관하게 즉시 거절합니다.
- **자동화 에이전트 환경 감지는 보조 신호일 뿐, 보안 경계가 아닙니다.** `show`는
  `CLAUDECODE` 등 알려진 에이전트 환경변수가 보이면 거절하지만, 이는 우회 불가능한
  방어가 아니라 실수 방지용 힌트입니다. 우회 플래그는 없습니다.
- **DVA는 키를 소유하지 않습니다.** `seal`도 `unseal`과 마찬가지로 age/KMS 해석은
  전적으로 sops에 위임하며, `.sops.yaml`의 creation rule이 없으면 sops 호출 전에
  거절합니다.
- **쓰기 안전성은 `unseal`과 동일한 원자적 쓰기 경로를 재사용합니다** — 대상 디렉토리에
  임시 파일을 만들고 fsync한 뒤 rename하며, 실패 시 기존 파일은 바이트 단위로
  그대로입니다.

#### 컨테이너로 전달되는 환경변수

위 우선순위는 변수의 **값**을 정합니다. 그 값이 **어디까지 가는지**는 실행 경로가
정합니다. `dva run`의 compose 경로에서 DVA는 병합된 선언 환경변수를 `-e KEY=VALUE`로
argv에 주입합니다.

| compose 경로 | `-e` 전달 |
|---|---|
| `method: run` (컨테이너 미실행) | O |
| `method: exec` — 설정값, 또는 실행 중 컨테이너에서 `run`이 자동 전환된 경우 | O |
| `steps:` 항목 (항상 `exec`) | O |
| `profiles:` 설정 시의 `up` | X — `docker compose up`에 `-e` 플래그가 없음 |

- 전달 대상은 **위 우선순위 체인이 만들어낸 병합 결과 전체**입니다 — `env_file`, global
  `vars`, `environment:`, site vars, plan vars, `--var`, 그리고 커맨드 자신의
  `environment:`. 어느 레이어에서 왔는지는 구분하지 않습니다.
- 반대로 호스트 환경 전체가 넘어가는 것은 **아닙니다**. `dva.yml`(또는 `--var`)에 선언된
  키만 대상이며, OS 값은 그 키를 덮어쓸 뿐 목록을 늘리지 않습니다. 선언하지 않은 호스트
  변수는 컨테이너에 전달되지 않습니다.
- `DVA_*`는 제외됩니다 (DVA 자체 런타임 변수 — [특수 변수](#특수-변수) 참조).
- kubectl 경로는 전달하지 않습니다. `kubectl exec`에 env 플래그가 없으며, pod의
  환경은 pod spec이 결정합니다.

> **주의**: 선언한 변수는 이미지에 내장된 값을 덮어씁니다. `dva.yml`에 `PATH`를
> 선언하면 exec 시 컨테이너의 `PATH`가 그 값으로 교체됩니다.

#### 실제 적용 결과 확인

`--dry-run`은 실행 대신 **해석 결과**를 출력합니다. 위 순서의 각 레이어가 실제로 몇 개
키를 얹었는지, 어떤 레이어가 비어 있는지를 그대로 보여주므로 "이 변수가 왜 이 값인가"를
추측 없이 확인할 수 있습니다.

```bash
dva up <plan> --dry-run
```

```text
Resolution:
  plan: resolved "local-dev"
  vars: env_file — declared [.env], applied at config load below every layer here
  vars: environment: — not declared
  vars: global vars — merged (2 keys)
  vars: environments."dev" — merged (1 key)
  vars: sites."local".vars — merged (1 key)
  vars: plans."local-dev".vars — merged (1 key)
  vars: cli --var — none passed
  vars: OS environment overrides every layer above
```

`down`, `stop`, `restart`도 동일합니다. 출력은 stderr로 나가므로 `--json`을 함께 써도
stdout의 JSON은 그대로 파싱됩니다. 각 레이어의 의미는
[docs/31-execution-plan-resolution.md](docs/31-execution-plan-resolution.md#4-3-vars-병합)을
참조하세요.

### health_checks

비-compose 서비스(로컬 프로세스 등)의 상태를 확인합니다. `start` 필드가 있으면 자동 시작도 합니다.

```yaml
health_checks:
  local-api:
    type: http           # http, tcp, command
    url: http://localhost:3000/health
    start: "npm run dev"
    start_hint: "Run 'npm run dev' in another terminal"
    timeout: 2           # 헬스체크 타임아웃 (초)
    ready_timeout: 30    # 시작 후 대기 (초)
```

`url:`·`address:`는 확인할 때마다 엔트리 vars(plan vars, 그다음 OS 환경)로 치환됩니다. 러너가 포트를
변수로 받으면 같은 변수와 기본값을 쓰세요(`url: http://127.0.0.1:${WEB_PORT:-3000}/`). 그래야 compare
비교안마다 자기 포트를 확인합니다.

process(native) 엔트리를 시작하기 직전, `http`/`tcp` 헬스체크 주소가 이미 연결을 받으면 `up`은
시작하지 않고 실패합니다. 그 포트는 다른 프로세스(다른 worktree의 개발 서버, 남은 실행 등)의 것이고,
그대로 시작하면 새 프로세스는 포트를 못 잡는데 헬스체크는 남의 서버에 닿아 ready로 보고되기 때문입니다.
기존 서버를 멈추거나 엔트리에 다른 포트를 주세요. 그래서 process 엔트리의 헬스체크는 그 엔트리가 직접
여는 포트를 가리켜야 합니다(의존 서비스 포트를 확인하려면 그 서비스의 엔트리에 둡니다).
`dva validate`는 process 엔트리의 헬스체크 포트가 다른 엔트리의 헬스체크나 dva.yml의 docker `ports:`
host 포트와 겹치면 미리 경고합니다. compose 파일의 포트는 읽지 않습니다(validate는 파일 I/O 없음).

dva가 시작한 프로세스가 끝났는데 헬스체크 주소가 계속 응답하면, 서버가 스스로 백그라운드로 빠져나가
(daemonize) dva의 추적을 벗어난 것입니다. `up`은 ready로 보고하지 않고 "escaped from tracking" 오류로
실패하며, `status`는 그 엔트리를 `error`로 표시하고 `!` 줄(`--json`은 `extra.escaped`)에 주소를 적습니다.
dva는 그 프로세스를 멈추지 않습니다 — 남은 단서가 포트뿐이고 포트는 소유의 증거가 아니기 때문입니다.
PID로 직접 멈추고 서버를 포그라운드로 실행하세요. 예: Astro dev 서버는 기본으로 백그라운드로 가므로
`ASTRO_DEV_BACKGROUND=0`을 엔트리 환경에 둡니다.
`dva stop`이 그 프로세스를 직접 멈춘 뒤라면, 이후 같은 포트에서 응답하는 것(직접 띄운 같은 서버나 다른
프로그램)은 빠져나간 서버가 아니므로 `status`는 `stopped`로 표시합니다. 다음 `up`이 새 프로세스를 시작하면
이 판단은 다시 적용됩니다.

헬스체크가 통과해도 응답한 쪽이 그 엔트리라는 보장은 없습니다. 그래서 프로세스가 살아 있으면 dva는
로컬 `http`/`tcp` 헬스 주소에서 listen 중인 소켓의 소유 pid를 조회해(macOS `lsof`, Linux `/proc`),
dva가 시작한 프로세스 그룹 밖이면 `up`을 "health port owner mismatch"로 실패시키고 `status`를 `error`로
표시합니다(`--json`은 `extra.port_owner`에 주소와 pid). 로컬 주소인데 조회할 수 없으면(그 밖의 OS, `lsof`
없음, 권한 부족) 통과나 실패로 치지 않고 "owner unverified"로 알립니다 — `up`은 경고 로그, `status`는 `?` 줄과
`extra.port_owner_unverified`. 원격 호스트 주소는 이 머신에서 확인할 수 없으므로 `up`에서는 경고하지 않고(debug
로그) `status`의 같은 `?` 줄에만 남깁니다.

다른 프로세스가 의도적으로 포트를 여는 엔트리는 헬스체크에 `owner: external`을 선언합니다. 대표적으로
`docker run -p`나 `docker compose up`을 포그라운드로 실행하는 엔트리는 macOS에서 Docker Desktop이 포트를
대신 열기 때문에 선언이 없으면 owner mismatch로 실패합니다. 선언된 주소는 소유자를 비교하지 않고, `status`에
`- … owner check skipped (declared external)` 줄(`extra.port_owner_external`)로 선언 사실을 보여 줍니다.
허용값은 `external` 하나이며 다른 값은 `dva validate`가 거부합니다.

```yaml
stack:
  web:
    process:
      command: docker run --rm -p 8080:80 nginx
    health_checks:
      ready:
        type: tcp
        address: localhost:8080
        owner: external   # Docker가 포트를 연다
```

### interaction (예약어와 훅)

`interaction:` 키는 `dva run <name>`으로 실행할 커맨드를 정의합니다. 이름이 내장
커맨드와 겹치면 `dva validate`가 exit 1로 실패하고, 설정을 읽을 때마다 경고가 출력됩니다.
선언이 버려지는 것은 아니며 짧은 형식만 내장 커맨드에게 넘어갑니다 — 아래 규칙을 따릅니다.

**예약어 29개** — 내장 커맨드 이름입니다:

```text
help  version   ls       compose  up      stop    down   build
run   provision validate manifest kubectl ktl     ssh    console
completion init  status   config   logs    restart show   doctor
skill agent-deny
ci secret job
```

**훅 가능 6개** — 예약어 중 `before`/`replace`/`after` 훅을 받는 것:

```text
build  down  logs  restart  stop  up
```

> `stack`/`app`/`infra`/`clean`은 예약어에서 빠졌습니다 (docs/43). 이제 그 이름의
> interaction은 정상 등록되어 `dva app`으로 바로 실행됩니다.
>
> 단 `interaction.clean.before`/`replace`/`after`를 쓰던 설정은 **`validate`가 exit 1로
> 거부**합니다. 훅을 실행하는 경로(`wrapWithHooks`)는 훅 가능 내장 커맨드에만 연결돼
> 있어서, 내장 `clean`이 사라진 지금 그 훅은 아무 데서도 돌지 않기 때문입니다. 조용히
> 넘기지 않는 이유는 훅이 죽어도 출력이 그대로라 사용자가 알아챌 신호가 없어서입니다
> (`before: [backup]`이 안 돌아도 결과는 정상으로 보입니다). teardown을 계속 확장하려면
> `interaction.down.before`/`after`로, `dva clean`을 독립 명령으로 남기려면
> `interaction.clean.exec`/`steps`로 옮기라는 안내가 에러 메시지에 실립니다.

판정 규칙:

| `interaction:` 키 | 훅 필드 | 결과 | 도달하는 호출 |
| --- | --- | --- | --- |
| 예약어 아님 | — | 정상 등록 | `dva <name>` |
| 훅 가능 예약어 | `before`/`replace`/`after` 중 하나 이상 | 내장 커맨드를 감싸는 훅으로 동작 | `dva <name>` (내장이 훅을 실행) |
| 훅 가능 예약어 | 없음 (`command:`만) | **충돌** — `validate` 실패 | `dva run <name>` |
| 훅 불가 예약어 | 무관 | **충돌** — `validate` 실패 | `dva run <name>` |
| `compose:ps`처럼 `:` 앞이 예약어 | 무관 | **충돌** — `validate` 실패 | **없음** (아래 참조) |
| `mytool:fast`처럼 `:` 앞이 예약어가 아님 | — | 정상 등록 | `dva mytool:fast` |

즉 `build`처럼 **예약어이면서 훅 가능한** 이름은 `command:`로 재정의할 수 없고
`replace:`로만 대체할 수 있습니다.

충돌은 **경고가 아니라 에러**입니다 — `dva validate`(= `dva config validate`)가 exit 1로
실패합니다. 다만 `ls`·`manifest`·`run`은 같은 설정을 읽고도 종료 코드 0으로 동작하므로,
설정이 "무효인 상태로 실행 중"일 수 있습니다. 충돌 여부는 `dva validate`로만 확정됩니다.

선언이 버려지는 것은 아닙니다. 짧은 형식(`dva build`)만 내장 커맨드에게 넘어가고, 선언한 커맨드
자체는 `dva run build`로 그대로 실행됩니다. `dva ls`와 `dva manifest`는 충돌한 키를
계속 보여주되 도달 가능한 호출을 함께 표시합니다 — `manifest`의 경우
`usage_example: "dva run build"`와 `shadowed_by_builtin: "build"` 필드입니다.

`compose:ps`처럼 `:` 앞이 **예약어인** 경우만 예외로 **어떤 호출로도 도달할 수
없습니다**: 짧은 형식은 내장 커맨드가 아니고, `run` 형식은 `compose:`를 서브프로젝트
참조로 읽어 `subproject 'compose' not found`로 실패합니다. 구분자를 바꾸는 것
(`compose-ps`)이 유일한 해결책입니다.

이 설명은 서브프로젝트 이름이 예약어가 아닐 때만 참입니다. `subprojects: {compose: ...}`가
있으면 `dva compose:ps`는 실패하는 대신 **자식의 `ps`를 조용히 실행합니다** — 위 문장이
불가능하다고 말한 호출이 다른 프로젝트의 다른 명령에 도달합니다. 그래서 `config validate`가
예약어와 같은 서브프로젝트 이름을 거부합니다(아래 [subprojects](#subprojects) 참조).

이 경우 `manifest`는 위의 `shadowed_by_builtin`과 다른 필드를 씁니다 — 도달 가능한 호출이
아예 없으므로 `usage_example`은 **생략되고**, 대신 `unroutable: "compose"`(문제의 접두사)와
`unroutable_reason`(전체 설명)이 실립니다. `dva ls --json`도 같은 값을 노출하고,
사람이 읽는 `dva ls`는 `(unreachable: ...)` 표시를 붙입니다. `usage_example`이 없다는 것
자체가 신호입니다: 실행하면 반드시 실패하는 문자열을 제안하지 않기 위한 것입니다.

`subcommands:`를 가진 키도 마찬가지입니다 — `compose:ps fast`처럼 파생된 항목 역시
접두사가 죽어 있으므로 동일하게 표시됩니다.

**예약어가 아닌 접두사는 도달합니다.** `mytool:fast`는 선언된 키 그대로 조회되어
`dva mytool:fast`로 실행됩니다(선언이 추론을 이깁니다). 부모가 `subprojects: {engine: ...}`를
선언한 상태에서 `engine:test`라는 리터럴 키를 **직접 선언할 수도 있습니다** — 아무것도 이를
막지 않습니다. 이 경우 리터럴 키가 이겨서 `dva engine:test`는 부모의 명령을 실행하고, 같은
이름의 자식 `test` 명령은 콜론 형식으로는 가려집니다(`dva run --project engine test`로만
도달). 이 충돌은 `warnLiteralKeyShadowsSubproject` 경고가 로드 시점에 잡아내고, 가려진
자식에 도달하는 `dva run --project` 형식을 함께 안내합니다.

이 경우 `manifest`의 서브프로젝트 항목은 세 번째 필드를 씁니다 — `shadowed_by_builtin`도
`unroutable`도 아닌 `shadowed_by_literal_key`입니다. 값은 콜론 형식을 가져간 부모 키
(`engine:test`)이고, `usage_example`은 생략되지 않고 실제로 도달하는 형식
(`dva run --project engine test`)으로 채워집니다. `shadowed_by_builtin`을 재사용하지 않는
이유는 그 필드가 `static_commands` 표에서 조회할 수 있는 이름을 가리키는데 부모의
interaction 키는 그 표에 없기 때문입니다. 같은 값을 `dva ls --project <name> -f json`도
노출하고, 사람이 읽는 `dva ls --project <name>`은
`(parent key '...' takes this name; run: ...)` 표시를 붙입니다.

**자식이 거부하는 키는 서브프로젝트 항목에서도 `unroutable`입니다.** 자식의
`dva config validate`가 거부하는 키(위 [예약어 및 자식 검증 규칙](#예약어-및-자식-검증-규칙))는
부모의 어떤 주소 형식으로도 실행되지 않으므로 `usage_example`이 **생략되고**
`unroutable`(문제의 내장 커맨드 이름)과 `unroutable_reason`(자식 자신의 진단)이 실립니다.
루트 `dynamic_commands`에서 `unroutable`이 예약어 **접두사**를 담는 것과 달리 여기서는
`status`처럼 키 자체가 예약어인 경우 그 이름이 그대로 들어갑니다 — 두 값은 "왜
`usage_example`이 없는가"라는 하나의 질문에 대한 답이라 같은 필드를 씁니다.
`dva ls --project <name> -f json`도 같은 값을 노출하고, 사람이 읽는 목록은
`(unreachable: subproject '...' rejects '...' — '...' is a reserved DVA command)` 표시를
붙입니다. 이 상태는 `shadowed_by_literal_key`와 절대 같이 실리지 않습니다: 도달하는 호출이
없는 키가 콜론 형식을 부모에게 빼앗겼다고 설명될 수는 없기 때문입니다.

이 규칙은 **살아 있는 예약어 집합**을 기준으로 판정합니다. 그래서 `app`이 내장 커맨드에서
빠진 지금 `app:build`는 unroutable이 아니라 평범한 interaction입니다 — 접두사가 더 이상
DVA가 소유한 이름이 아니기 때문입니다.

이름을 바꿀 때 `dva`가 제안하는 형태는 **콜론을 모두** 없앤 것입니다
(`compose:sub:cmd` → `compose-sub-cmd`). 콜론이 남아도 라우팅 자체는 되지만, 예약어 접두사가
사라지면서 `validate`가 붙여 주던 표시도 함께 사라지므로 제안대로 전부 없애는 편이
읽기에 명확합니다.

```yaml
interaction:
  build:                    # 예약어 + 훅 가능
    replace:                # command: 를 쓰면 충돌 → dva build 는 내장이 실행
      - step: "빌드"          # step: 은 라벨 — 실행할 명령은 run: 에 씁니다
        run: "make build"
    after:
      - step: "완료 알림"
        run: "echo built"

  my-build:                 # 예약어 아님 → 자유롭게 정의
    command: "make build"
```

실행 순서는 `before` → (`replace` 또는 내장 커맨드) → `after`입니다. 훅 스텝
안에서 `dva`를 다시 호출해도 재귀 가드가 걸려 안쪽 호출은 훅 없이 내장 커맨드만
실행합니다.

**훅 항목의 plan 스코프 (`plans:`)** — 훅 스텝 하나를 특정 plan에서만 돌리려면 그 항목에
`plans:`를 답니다. `plans:`가 없는 항목은 **모든 plan에서 실행**됩니다 — 이 규칙 이전에
쓰인 모든 설정이 생략으로 그렇게 말하고 있기 때문입니다.

```yaml
plans:
  design: {entries: [{name: compose}]}
  verify: {entries: [{name: compose}]}

interaction:
  up:
    after:
      - step: "Penpot 계정 시드"
        plans: [design]        # dva up design 에서만 실행
        run: "./scripts/seed-penpot.sh"
      - step: "헬스 요약"
        run: "./scripts/summary.sh"   # 필터 없음 → 모든 plan에서 실행
```

| 훅 항목 | 라우팅된 plan | 실행 |
| --- | --- | --- |
| `plans:` 없음 | 있음 | 실행 |
| `plans:` 없음 | 없음 (`dva up`) | 실행 |
| `plans: [design]` | `design` | 실행 |
| `plans: [design]` | `verify` | 건너뜀 |
| `plans: [design]` | 없음 (`dva up`) | 건너뜀 |

건너뛴 스텝은 조용히 사라지지 않고 이유와 함께 stderr에 한 줄 남습니다 — 훅이 안 도는
것과 훅이 죽은 것은 출력만 봐서는 같기 때문입니다:

```text
[hook:after:up] Penpot 계정 시드 — skipped: plans: [design], running plan is 'verify'
```

`plans:`에 **선언되지 않은 plan 이름**을 쓰면 경고가 아니라 `dva validate` **에러**입니다.
오타 난 필터는 어떤 plan과도 안 맞아 항상 건너뛰는데, 그 모습이 올바른 필터가 하는 일과
완전히 같아서 실행 출력만으로는 구분할 수 없기 때문입니다.

`plans:`는 **훅(`before`/`replace`/`after`)에서만** 동작합니다. `provision:` 프로파일과
`interaction.*.steps`는 같은 항목 타입을 공유해서 키가 파싱은 되지만 비교할 plan 자체가
라우팅되지 않으므로 필터가 버려집니다 — 그 스텝은 **필터 없이 그대로 실행**됩니다.
`dva validate`가 경고로 알려 줍니다(`parallel:`이 반대 방향으로 같은 구조를 갖습니다).

`replace` 훅이 전부 필터로 걸러지면 내장 커맨드가 그대로 실행됩니다. `replace`가 선언돼
있다는 사실이 아니라 **이번 실행에 남은 `replace` 스텝이 있는지**로 판정하므로, plan을
안 타는 실행에서 아무것도 안 도는 상태가 되지 않습니다.

예외는 되돌아갈 내장 동작이 없는 한 자리뿐입니다 — `mode.build: native`의 중첩 실행
경로(`DVA_HOOK_DEPTH>0`)에서 `build`의 `replace`가 전부 걸러지면, dva는 조용히 넘어가지
않고 무엇이 걸렀는지 말하는 에러로 실패합니다. `native`는 "빌드는 `replace`가 한다"는
선언이라 내장 빌드가 존재하지 않기 때문입니다.

설계 근거: `docs/64-plan-scoped-interaction-hooks.md`.

**`--dry-run`/`--explain`은 `run:`에 적힌 `dva …` 재귀 호출 안쪽까지 들여다보지 않습니다.**
`steps[].run: "dva down other-plan"`처럼 스텝이 다른 `dva` 명령을 그대로 문자열로 호출하면,
바깥쪽 `dva --dry-run run <name>`은 그 줄을 `run: dva down other-plan`이라는 **문자열
그대로만** 보여 줍니다 — `other-plan`이 실제로 down될 엔트리 목록·순서(wave order)는 계획에
나타나지 않습니다. 안쪽 계획까지 보려면 `dva --dry-run down other-plan`을 따로 실행하세요.

### interaction 실행 대상 (`service:` / `pod:`)

interaction이 **무엇을 대상으로** 실행되는지는 다음 필드로 고릅니다 (서로 배타적 권장).

| 필드 | 선택되는 러너 | 비고 |
|------|----------------|------|
| `service:` | Docker Compose | `docker compose exec/run <service> …` |
| `pod:` | kubectl | `kubectl exec` — 값 `name` 또는 `name:container` (`parsePod`) |
| (둘 다 없음) | local | 호스트에서 직접 실행 |

#### `workdir:` — 러너별 의미

| 러너 | `workdir:`의 기준 |
|------|-------------------|
| local | **호스트** 디렉터리. 상대 경로는 `dva.yml`이 있는 디렉터리 기준이며, 어느 하위 폴더에서 `dva run`을 호출해도 같은 곳에서 실행됩니다. 없는 디렉터리면 `workdir "sub": directory not found (resolved to …)` 오류로 실패합니다. |
| Docker Compose | **컨테이너 안** 경로 (`docker compose exec/run --workdir`). `script:`/`script_file:` 호스트 폴백에서는 무시됩니다. |
| kubectl | 사용하지 않음 |

```yaml
interaction:
  engine-test:
    runner: local
    workdir: dripter-engine-ktor   # `cd dripter-engine-ktor && …` 체인 대신
    command: ./gradlew test
```

#### `pod:` 와 kubectl 실행 형태

`pod:`가 있으면 kubectl 러너가 쓰입니다. 그 안에서 실제 작업 선언은 다음 중 하나입니다
(우선순위: `steps` > `script_file` > `script` > `command` 리스트 > `command` 스칼라).

| 형태 | kubectl에서 하는 일 |
|------|---------------------|
| `command:` (스칼라) | `kubectl exec … -- <cmd>` (한 번, TTY 가능) |
| `command:` (리스트) | 줄마다 `kubectl exec` (실패 시 중단; 리스트는 TTY 없음) |
| `steps:` | 스텝마다 exec (라벨 있는 시퀀스) |
| `script:` / `script_file:` | **파드 안에서** `sh -c <body>` 로 실행. shebang은 따르지 **않음** — schema가 shell 스크립트로 문서화하고, 파드에 호스트 인터프리터 경로가 없을 수 있음. 호스트에서 shebang으로 돌리려면 local 러너를 쓰세요. |

**compose와의 차이:** `service:` + `script:`/`script_file:` 은 compose 러너가 네이티브로
지원하지 않아 **호스트 local 실행으로 폴백**합니다. 같은 YAML을 `pod:`로 바꾸면 스크립트는
클러스터 안에서 돌아가므로, 대상 파일시스템·DB가 달라집니다.

**local 러너에서 `script_file:`은 exec 방식입니다.** `script:`(인라인)는 임시
파일로 떨궈 실행하기 전에 shebang이 없으면 `#!/bin/sh`를 자동으로 붙입니다. `script_file:`은
그런 보정 없이 선언된 파일 경로를 그대로 `exec`합니다(`internal/exec/exec.go`
`ExecScriptFile`) — 그래서 대상 파일에 **shebang 줄과 실행 권한(`chmod +x`)이 모두** 있어야
합니다. 빠진 쪽에 따라 실패 메시지가 갈립니다 — 실행 권한이 없으면 `permission denied`,
권한은 있는데 shebang이 없으면 `exec format error`입니다. 후자를 권한 문제로 읽고 `chmod`을
반복하는 것이 흔한 헛수고입니다.

**interaction의 `runner:`가 받는 값은 `local`/`compose`/`docker-compose`/`docker_compose`/
`kubectl`뿐입니다.** 그 밖의 값은 `dva config validate`, `dva run`, `--dry-run`이 모두 오류로
거부합니다. `runner: native`도 interaction에서는 거부됩니다.
stack 쪽 `native` 러너는 별개의 표면이고, 그쪽에도 `script_file:`은 없습니다
(`NativeRunnerConfig`의 필드는 `dir`/`build`/`post_build`/`run`/`env`/`stop_timeout`뿐).

**이 제약은 compose에도 그대로 적용됩니다.** 바로 위에서 말한 대로 compose 러너는
`script:`/`script_file:`을 네이티브로 지원하지 않고 호스트 local 실행으로 폴백하므로, 실제로
실행하는 코드는 같은 `ExecScriptFile`입니다 (`internal/runner/docker_compose.go`의
`formScriptFile, formScript` → `LocalRunner`). 제약이 없는 쪽은 **kubectl 하나뿐**입니다 —
거기서만 `sh -c <body>`로 파드 안에서 돌기 때문에 shebang도 실행 권한도 필요 없습니다
(`internal/runner/kubectl.go`).

```yaml
interaction:
  rails-console:
    pod: web                    # 또는 web:app (컨테이너 지정)
    command: bundle exec rails console
  seed-in-pod:
    pod: web
    script: |
      set -e
      bundle exec rails db:seed
```

### interaction의 환경변수 입력

interaction 커맨드에는 **파일에서 환경변수를 읽는 필드가 없습니다**. 커맨드 하나에만
필요한 값은 그 커맨드의 `environment:`에 직접 적고, 여러 곳이 공유하는 입력은 최상위
`env_file:`에 선언합니다.

`interaction.<name>.env_file:`(그리고 `subcommands.*.env_file:`)은 **schema가 거부합니다**.
`dva config validate`는 선언 위치에 path-scoped 제거 안내를 붙인 오류로 실패하고,
`dva config migrate`는 파일을 고치지 않은 채 `Blocked`로 보고합니다. 최상위 `env_file:`은
그대로 유효합니다.

### Seed 단축 명령

`seed-list`와 `seed-plan`을 단일 command로 정의하면 `dva seed list`, `dva seed plan --dataset ID`를 씁니다. 계획 기본값은 `--profile development`입니다. 기존 `list`, `plan` 하위 명령이 우선합니다.
`dva seed --profile NAME`은 `seed`를 호출합니다. `dva seed --dataset ID`는 단일 command인 `seed-dataset`에 ID만 전달합니다. 미등록 시 실패합니다. DB 준비는 별도 작업입니다.

### interaction.subcommands (`default_args` 상속)

`subcommands:`의 자식은 부모의 필드를 물려받습니다. 대부분은 "자식이 선언하면 자식 값,
아니면 부모 값"이라는 단순한 규칙이지만 **`default_args`만 다릅니다** — 자식이 아무것도
선언하지 않아도 버려질 수 있습니다.

`default_args`는 *그것이 쓰여진 커맨드에 속한 인자*이기 때문입니다. 자식이 실행할 것을
다시 선언하면 부모의 인자는 그 커맨드가 요구한 적 없는 인자가 됩니다.

| 자식이 선언한 것 | `default_args` 결과 |
| --- | --- |
| `default_args:` | **자식 값**이 이깁니다 (부모 값은 버려짐) |
| `command:` (스칼라 또는 리스트) | **비워집니다** — 인자 없이 시작 |
| `script:` / `script_file:` / `steps:` | **비워집니다** — 위와 같은 이유 |
| 아무것도 없음 (`description:`만 있는 컨테이너) | **부모 값을 물려받습니다** (커맨드도 함께) |

마지막 줄이 그룹 하나가 인자 목록 하나를 공유하게 해 주는 규칙입니다.

```yaml
interaction:
  rails:
    command: "bundle exec rails"
    default_args: "-e development"
    subcommands:
      db:                              # 컨테이너 → `bundle exec rails -e development`
        subcommands:
          migrate:
            command: "db:migrate"      # 재선언 → `db:migrate` (인자 없음)
      console:
        command: "console"             # 재선언 → `console` (인자 없음)
      test:
        default_args: "-e test"        # 자식 값 → `bundle exec rails -e test`
      lint:
        script: "bundle exec rubocop"  # 재선언 → 인자 없음
```

확인은 `dva run <name> --explain`으로 합니다. `--json`을 붙이면 `arguments` 키에 같은
값이 실립니다. 이 키는 *실제로 전달될 인자*이며, 명령줄에 직접 쓴 인자가 아닙니다.

명령줄 인자를 직접 주면 `default_args`는 **덧붙지 않고 통째로 대체됩니다** —
`dva run rails test smoke`는 `bundle exec rails smoke`이지
`bundle exec rails -e test smoke`가 아닙니다.

단, `-`로 시작하는 인자는 `dva run` 자신의 플래그로 먼저 해석됩니다. `dva run rails test -p
4000`의 `-p`는 `--publish`로 먹히고 커맨드에는 아무것도 전달되지 않습니다 (`default_args`가
그대로 남습니다). 플래그처럼 생긴 인자를 넘길 때는 `--`로 끊습니다 —
`dva run rails test -- -p 4000`.

`default_args`를 실제로 소비하는 것은 단일 `command:` 실행 경로뿐입니다. `script:`,
`script_file:`, `steps:`로 실행되는 커맨드는 인자를 받지 않습니다 — 위 표에서 이들이
상속에서 제외되는 이유이기도 합니다.

> 여기서 말하는 상속은 **한 설정 파일 안에서 부모 노드 → 자식 노드** 방향입니다.
> 설정 레이어 사이(base ← modules ← subprojects)의 병합은 다른 축이며
> [docs/30-config-merge-semantics.md](docs/30-config-merge-semantics.md)가 다룹니다.

### interaction 파괴적 명령과 agent-deny (`destructive:`)

데이터베이스 초기화(`db reset`)나 캐시 플러시(`redis flush`)처럼 실행 시 데이터 손실을
유발할 수 있는 작업에는 `destructive: true`를 선언합니다.

```yaml dva.yml
version: "0.1.0"
interaction:
  db:
    description: "Database management"
    command: "bin/db"
    destructive: true
    subcommands:
      reset:
        description: "Reset database (inherits destructive)"
        command: "bin/db reset"
      migrate:
        description: "Run migrations (explicitly safe)"
        destructive: false
        command: "bin/db migrate"
```

- **상속과 오버라이드**: 부모 노드가 `destructive: true`이면 자식 서브커맨드도 이를 기본 상속하며, 자식이 `destructive: false`를 명시하여 끌 수 있습니다.
- **대화형 confirm 프롬프트**: 터미널에서 파괴적 interaction을 실행하면 확인 프롬프트(`[y/N]`)가 나타나며, `--yes` (`-y`) 플래그를 붙이면 확인 없이 즉시 실행됩니다. 터미널이 아닌 환경(CI, 비대화형 파이프 등)에서 `--yes` 없이 실행하면 에러로 즉시 중단됩니다.
- **agent-deny 투영**: `dva agent-deny install --scope project` 실행 시, 프로젝트 `dva.yml`에서 `destructive: true`로 마크된 모든 명령에 대해 `Bash(dva <name> *)` 및 `Bash(dva run <name> *)` deny 패턴이 Claude Code 설정(`settings.json`)에 자동 투영되어 AI 코딩 에이전트의 오작동을 차단합니다.

### subprojects

모노레포에서 서브프로젝트별 dva.yml을 참조합니다.
기본 연결 대상은 `plans`, `interactions`, 필요시 `provision`입니다.

```yaml
subprojects:
  backend:
    path: ./services/backend
    import:
      plans: [local-dev]
      interactions: [shell, logs]
      provision: [setup]
```

실행 이름은 canonical namespace를 사용합니다.

```bash
dva up backend/local-dev
dva run backend/shell
dva provision backend/setup
```

Imported plan은 child의 stack, environment, site, vars, env_file, lifecycle hook, endpoint와
readiness를 사용합니다. Parent의 같은 이름 선언은 섞이지 않으며, canonical name과 명시적 alias는
같은 child owner를 실행합니다. Plan runner의 상대 경로와 process state도 해당 subproject root를
기준으로 합니다. `interaction`과 `provision` 역시 같은 root 기준으로 실행됩니다.

`manifest`와 `dva ls --json`은 각 항목이 어디서 왔는지를 `owner` 필드로 밝힙니다. 값은
그 항목을 import한 서브프로젝트 이름이거나, 이 dva.yml이 직접 선언한 항목이면 `root`
입니다. 앞의 `shadowed_by_builtin`·`unroutable` 계열과 달리 `owner`는 **항상** 실립니다 —
모든 항목에 owner가 하나씩 있으므로 "없음"이 신호가 될 여지가 없기 때문입니다.
`dva ls --project <name> -f json`의 모든 행은 그 서브프로젝트가 직접 선언한 것이므로
owner가 프로젝트 이름 자체입니다.

`as:` alias를 준 import는 두 주소로 도달합니다. 이때 canonical 주소
(`<subproject>/<name>`) 항목에는 `aliases`가, alias 항목에는 `alias_of`가 실립니다. 두
필드 모두 해당하지 않으면 생략되므로, 주소가 하나뿐인 항목은 둘 다 없습니다 — 위
마커들과 같은 "존재 자체가 신호" 계약입니다. 이 마커는 최상위 키에만 붙습니다:
`subcommands:`로 파생된 행(`backend/db`를 `as: database`로 import했다면
`backend/db migrate`와 `database migrate`)은 부모 주소를 통해서만 도달하므로 부모 행의
마커가 그대로 답이 됩니다. 사람이 읽는 `dva ls` 표에는 이 마커가 표시되지 않습니다 —
기계가 읽는 두 출력에만 실립니다.

Subproject `path`는 absolute path나 parent 밖을 가리키는 `../` path도 사용할 수 있습니다.

#### `exclude_tags`가 거르는 대상

`subprojects.<name>.exclude_tags`는 **자식 자신의 interaction 태그만** 거릅니다. 부모가
자식 interaction을 부르는 세 경로가 모두 걸립니다 — `dva <p>:<k>` 축약형과
`dva run --project <p> <k>`는 같은 `runSubprojectCommand`로 합류하고(`internal/cli/run.go`),
목록 쪽은 `dva ls --project <p>`가 따로 거릅니다(`internal/cli/list.go`). 셋 다
`subCfg.FilterInteractions(sub.ExcludeTags)` 한 줄을 지납니다.

**import 경로 `<p>/<k>`는 이 필터를 타지 않습니다.** `resolveSubprojectImports`는
`subCfg.Interaction[name]`을 직접 읽으므로(`internal/config/subproject.go`), `import:`으로
끌어온 이름은 `exclude_tags`에 걸린 태그를 달고 있어도 부모 namespace에 그대로 나옵니다.
감추려면 `import:` 목록에서 빼야 합니다 — 태그로는 안 됩니다.

**compose 서비스와 그 태그는 이 필드가 전혀 건드리지 않습니다.** `internal/config/tag_filter.go`의
`GetComposeServicesExcluding`/`GetComposeServicesIncluding`/`GetExcludedComposeServices`는
테스트 외에 부르는 곳이 없습니다. compose 태그 이름을 `exclude_tags`에 적으면 오류도 경고도
없이 아무 일도 일어나지 않습니다. 부모가 자신의 stack 엔트리를 태그로 고르거나 빼는 것은
`dva up/down/stop --tags`/`--exclude-tags`가 하는 별개의 일이며(위
[라이프사이클 플래그](#라이프사이클-플래그) 참조), `exclude_tags`와 이름이 비슷해도 서로 다른
축입니다.

##### 같은 설정에서 네 경로를 직접 돌려본 결과

부모가 `exclude_tags: [infra]`로 자식의 `compile`을 가리면서 동시에 `import:`으로 끌어온
경우입니다.

```yaml
# ./dva.yml
version: "0.1"

subprojects:
  engine:
    path: ./engine
    exclude_tags: [infra]
    import:
      interactions:
        - compile
```

```yaml
# ./engine/dva.yml
version: "0.1"

interaction:
  compile:
    description: "build the engine"
    tags: [infra]
    command: echo compile
  smoke:
    description: "smoke test"
    tags: [test]
    command: echo smoke
```

| 명령 | 결과 |
|------|------|
| `dva ls` | `engine/compile  # build the engine` — import 이름이 그대로 보입니다 |
| `dva ls --project engine` | `smoke  # smoke test` — `compile`이 빠집니다 |
| `dva engine:compile` | ``ERROR: command `compile` not found in subproject `engine`. Run 'dva ls --project engine'`` (exit 1) |
| `dva run --project engine compile` | 같은 에러, exit 1 — 축약형과 합류하는 경로입니다 |
| `dva run engine/compile` | `compile` (exit 0) — 실행됩니다 |

같은 interaction 하나가 **동시에 감춰져 있고 실행 가능합니다.** 그리고 에러 메시지가
가리키는 `dva ls --project engine`은 바로 그것을 보여주지 않는 목록입니다 — 태그로
감췄다고 믿고 이 에러를 만나면 원인을 찾을 단서가 없습니다. `import:`에서 빼는 것이
유일한 차단 방법인 이유입니다.

#### 예약어 및 자식 검증 규칙

**서브프로젝트 이름은 예약어일 수 없습니다.** `up`, `run`, `config` 같은 내장 커맨드 이름을
서브프로젝트 이름으로 쓰면 `dva config validate`가 거부합니다. 같은 규칙이 이미 interaction
키에 적용되어 있으므로(`compose:ps`는 도달 불가로 거부됨), 서브프로젝트만 예외로 두면 한
철자가 섹션에 따라 하드 에러이기도 하고 동작하는 경로이기도 한 상태가 됩니다. 이름을
바꾸세요(`up-project`).

**자식이 거부하는 키는 부모 경로로도 도달하지 않습니다.** 자식의 `dva config validate`가
거부하는 interaction 키(예약어 키, 예약어 접두사 키)는 부모의 세 주소 형식 — `dva run
--project <p> <k>`, `dva <p>:<k>`, `import`를 통한 `<p>/<k>` — 어느 것으로도 실행되지
않습니다. 부모는 자식이 거부할 주소를 제공하지 않습니다. 에러는 어떤 규칙이 걸렸는지와
자식 자신의 진단을 함께 출력하므로 부모 디렉토리에서 바로 고칠 수 있습니다.

거부는 키 단위입니다 — 자식에 문제 있는 키가 하나 있어도 나머지 키는 그대로 import되고
실행됩니다.

### endpoints

사용자에게 노출할 URL을 선언합니다. `dva show`/`dva up` 성공 후 요약에 표시됩니다.

```yaml
endpoints:
  api:
    url: "http://localhost:8080"
    label: "API"
    tags: [core]
  web:
    source: "web:3000"        # compose "service:host_port" — url은 자동 계산
    label: "Web"
```

| 필드 | 설명 |
|------|------|
| `url` | 직접 명시하는 URL |
| `source` | `"<이름>:<host_port>"` 표기. `url`이 비어 있으면 `http://localhost:{host_port}`로 조립됩니다(잘 알려진 비-HTTP 서비스 이름이면 스킴 없이 `localhost:{host_port}`). **compose 파일을 읽지 않습니다** — 포트는 이 문자열에 적힌 값을 그대로 쓰므로 compose의 포트 매핑과 자동으로 동기화되지 않고, 이름 조각은 스킴 선택에만 쓰입니다(`internal/config/config.go` `ResolveEndpoints`). `url`이 있으면 `source`는 무시됩니다 |
| `label` | 표시용 이름 |
| `tags` | 표시 대상을 좁히는 태그. **좁히는 주체는 설정뿐입니다** — `plans.<name>.endpoint_tags`(`internal/cli/plan_lifecycle.go`)만 이 값을 봅니다. `modes.<name>.endpoint_tags`는 제거된 구버전 입력이며 migrate로 plan에 옮깁니다. CLI의 `--tag`/`--tags`와는 무관합니다(그 플래그는 lifecycle 엔트리를 거르지 endpoint를 거르지 않습니다). `dva status`는 아예 거르지 않고 전부 출력합니다 |
| `paths` | sub-path → 설명 맵 |

**`url:`과 `source:`는 `${VAR}`/`${VAR:-default}`를 치환하지 않습니다** — 아래
[변수 참조 문법](#변수-참조-문법)의 대상(`environment:`, `env_file`, `vars`, interaction
`command` 등)에 `endpoints`는 들어 있지 않습니다. `dva show`는 `ep.URL`을 원문 그대로
출력하므로(`internal/cli/endpoints.go`), 포트를 바꿔야 한다면 `endpoints.<name>.url` 또는
`source:`에 리터럴 값을 직접 쓰세요 — `${PORT}` 같은 참조를 넣으면 치환되지 않은
문자열 그대로 노출됩니다.

어느 쪽을 쓰든 **포트는 손으로 적힌 두 번째 사본입니다.** `source: "web:3000"`은
`url: "http://localhost:3000"`보다 짧을 뿐, compose의 포트 매핑을 바꾸면 둘 다 똑같이
낡습니다. `source:`는 중복 기재를 없애주는 장치가 아니며, 줄이는 건 표기뿐입니다.

### composes (cross-project plan composition)

Root plan이 이미 import된 child plan들을 순서대로 실행합니다. `composes:`가 있는 plan은
자신의 `entries:`를 가질 수 없고(상호 배타), 다른 composition plan을 다시 compose할 수도
없습니다 — recursion과 composition-of-composition을 구조적으로 거부합니다.

**composition plan은 `environment:`/`site:`/top-level `vars:`를 선언할 수 없습니다** — 적용할
자신의 stack 엔트리가 없으므로 셋 중 하나라도 있으면 `dva config validate`가 에러로
거부합니다(`plan "X" is a composition plan (composes:) and cannot declare environment: —
each composed child keeps its own owning environment`, 같은 문구가 `site:`/`vars:`에도
있습니다, `internal/config/composition_plan.go`). 각 composed child가 자기 자신의
environment/site/vars를 이미 갖고 있으므로, child별로 다르게 주려면 `composes[].vars`로
개별 override하세요.

```yaml
subprojects:
  api:
    path: ../api
    import:
      plans:
        - name: deploy
  web:
    path: ../web
    import:
      plans:
        - name: deploy
plans:
  release:
    composes:
      - plan: api/deploy
        order: 0
      - plan: web/deploy
        order: 1
        depends_on: ["api/deploy"]
```

*Before(composition 없이)* — 사용자가 수동으로 두 명령을 순서대로 실행:

```bash
dva up api/deploy
dva up web/deploy
```

*After(위 `release` composition plan 추가 후)*:

```bash
dva up release
```

한 번의 호출로 wave 순서(`api/deploy` → `web/deploy`, `depends_on`이 강제하는 순서)를
지키며 실행되고, 실패 시 이미 성공한 child를 LIFO 순서로 자동 rollback합니다(plain
teardown, `--no-rollback`으로 끌 수 있습니다). 기존 `dva up api/deploy` 단독 호출은
`release`의 존재와 무관하게 계속 동일하게 동작합니다 — composition은 기존 이름 위에 새
selector(composition plan 이름)를 추가할 뿐입니다.

`dva status release`는 project 단위(`api`, `web`)로 집계된 상태를 보고합니다. Rollback
자체가 실패하면(예: child가 외부에서 이미 지워진 경우) 원래 실패의 에러 메시지는 그대로
유지되고, rollback이 실패한 child는 `rollback_failed`로 표시됩니다 — 그 상태에서 같은
`dva up release`를 다시 실행하면 root가 새로 resolve해 각 child의 실제 상태를 다시
물어보므로, 이미 up인 child는 child 자신의 idempotent up으로 통과하고 실패했던 child만
재시도됩니다(새 플래그나 저장된 상태 파일 없이). Rollback 실패 시 원래 에러 메시지 뒤에
"rollback of X failed ... manual verification required" 진단 문장이 `diagnostic:` 줄로
함께 출력됩니다(사람이 읽는 출력 한정, `--json`은 기존 `rollback.failed` 필드만 그대로
유지합니다).

`dva restart release`는 `up`처럼 전체를 stop한 뒤 다시 up하지 않습니다 — wave 순서대로
child를 하나씩, 그 child 자신의 restart(stop 후 up)로 재시작하고, root는 child 단위로만
순서를 줍니다. 따라서 한 child의 restart 실패가 이미 재시작을 마친 다른 child를 rollback
하지 않습니다(composition 전체를 되돌릴 rollback 자체가 없으므로 `--no-rollback`은 `up`
에서만 의미가 있고 `restart`에서는 계속 거부됩니다). Stop이 실패한 child는 그 child의
up을 건너뛰고, up까지는 성공했지만 뒤이은 readiness 체크가 실패한 child는 실패로
표시됩니다 — 두 경우 모두 "manual verification required" 진단 문장으로 어떤 child가
어떤 상태로 남았는지(재시작 전 상태를 그대로 유지하는지, 내려간 채로 남았는지)를
사람이 읽는 출력에 알려줍니다.

### 변수 참조 문법

`environment:`, `env_file`, `vars`, interaction `command` 등 문자열 값 안에서 다음 형식을
확장합니다.

| 형식 | 동작 |
|------|------|
| `$VAR`, `${VAR}` | 값으로 치환. 미정의면 원문 그대로 남김 |
| `${VAR:-default}` | VAR가 **미정의 또는 빈 문자열**이면 `default` 사용 (POSIX 셸과 동일) |
| `${VAR-default}` | VAR가 **미정의**일 때만 `default` 사용 (빈 문자열은 그대로) |

`default` 부분도 다시 확장되므로 `${DB_HOST:-${HOST}:5432}`처럼 중첩할 수 있습니다.
`${VAR:+alt}`, `${VAR:=x}`, `${VAR:?msg}`, `$#`는 지원하지 않으며 `dva validate`가
경고합니다.

### 특수 변수

| Variable | Description |
|----------|-------------|
| `DVA_OS` | 현재 OS (`linux`, `darwin`, `windows`) |
| `DVA_WORK_DIR_REL_PATH` | 작업 디렉토리 상대 경로 |
| `DVA_CURRENT_USER` | 현재 사용자명 (`username`) |
| `DVA_CURRENT_UID` | 현재 사용자 UID (숫자) |

### 설정 파일 로딩 순서

1. `DVA_FILE` 환경변수 (설정 시)
2. 현재 디렉토리에서 루트까지 `dva.yml` 탐색
3. `.sb/dva/*.yml` 모듈 병합
4. `dva.override.yml` 오버라이드 적용

## LLM Integration

DVA는 LLM 에이전트(Claude, Cursor 등)와의 통합을 위한 기능을 제공합니다.

- `am run dva-discover` — 프로젝트 분석 및 dva.yml 설정 후보 탐색
- `am run dva-improve` — dva.yml AI 개선 (기존 파일 수정)
- `am run dva-improve -p mode=rewrite` — dva.yml AI 개선 (처음부터 재작성, 명시적 opt-in)
- `dva config docs` — CLAUDE.md/AGENTS.md 가이드 생성/갱신
- `am run dva-improve-guided` — Claude Code 대화형 가이드 모드
- `dva manifest` — 구조화된 커맨드 매니페스트 (JSON/YAML)
- `dva config show` — 병합된 최종 설정 출력
- `--json` 글로벌 플래그 — 모든 출력을 JSON으로
- `claude-plugin/` — Claude Code 플러그인

### 실행 디렉토리 요구사항

`dva-improve` 계열 플로우는 **대상 프로젝트 디렉토리에서 실행**해야 합니다.

```bash
cd /path/to/project
am run dva-discover           # 비표준/다중 프로젝트의 우선 분석 경로
am run dva-improve            # target 기본값 "." — 기존 설정 개선
# 전체 재작성은 명시적으로 opt-in
am run dva-improve -p mode=rewrite
```

`target`을 다른 경로로 넘기면 플로우가 첫 쓰기 이전에 중단됩니다. agent-mesh는
`file`/`read_file` 경로를 **실행 디렉토리** 기준으로 해석하고 그 밖으로의 쓰기를
거부하는 반면 `shell` 스텝은 `cd`를 따르기 때문에, 두 경로가 갈리면 설정 백업이
기록되지 않은 채 에이전트가 설정을 수정하는 상태가 됩니다. 되돌릴 스냅샷이 없는
수정을 막기 위해 `check_run_dir` 가드가 실행 디렉토리와 target을 함께 출력하고
멈춥니다.

### 설정 백업과 복원

플로우는 설정을 수정하기 전에 `backups/dva/<이름>.<타임스탬프>.bak` 로 스냅샷을
남깁니다. git이 덮지 못하는 창 — 실행 시점의 **미커밋 로컬 수정** — 을 위한 것입니다.

```bash
ls -1 backups/dva/*.bak                       # 목록 (마지막 줄이 최근)
cp backups/dva/dva.yml.20260818-163000.bak dva.yml
dva validate
```

어느 스냅샷을 고를지, 스냅샷이 덮지 않는 변경, 보존 정리는
[docs/50-improve-flow-backup-and-restore.md](docs/50-improve-flow-backup-and-restore.md)
를 참조하세요.

## 원격 산출물 작업

`secrets`는 암호화 출처와 전송 대상, `jobs`는 종료하는 원격 산출물 작업을 선언합니다.
명령·설정·실패 및 재개 규약은 [원격 산출물 작업](docs/62-remote-artifact-jobs.md)을 따릅니다.

### 이름으로 SOPS source 편집

`secrets.sources`에 선언한 이름으로 암호화 파일을 직접 편집하거나 현재 creation rule로
재암호화할 수 있습니다. 평문 `env_file` target이나 원격 `targets` 선언은 필요하지 않습니다.

```yaml
subprojects:
  api: {path: services/api}
secrets:
  sources:
    app: {sops: .env.enc}                         # 기본 format: dotenv
    cluster: {sops: deploy/secret.yaml, format: yaml}
    api: {sops: .env.enc, project: api}           # services/api/.env.enc
```

```bash
dva secret edit app
dva secret reseal cluster
dva secret edit api
dva secret edit local --project api               # api의 dva.yml에 선언된 local
```

`format`은 `dotenv`, `yaml`, `json`, `ini`, `binary` 중 하나입니다. 생략하면 `dotenv`이며,
Kubernetes 전송 대상이 참조하는 source는 기존 설정과 호환되도록 `yaml`로 추론합니다.
GitHub Actions 대상은 `dotenv`, Kubernetes 대상은 `yaml` source만 허용합니다.

`project:`는 같은 설정의 `subprojects` 이름을 가리키며 `sops` 경로의 기준을 그 하위
프로젝트 디렉토리로 바꿉니다. 절대 경로, 기준 디렉토리 밖으로 나가는 경로와 symlink
경로 성분은 거부합니다. `--project api`는 이와 달리 api의 `dva.yml`을 소유 설정으로
선택하므로 부모가 선언한 source는 보이지 않습니다. 이때 선택된 child source의 `project:`는
거부하며 손자 프로젝트는 선택하지 않습니다.

규칙 파일은 소유 설정의 `sops:`에 따라 고릅니다. 기본값은 암호화 파일에서 소유 설정
루트까지 가장 가까운 `.sops.yaml`이며, `lookup: root` 또는 `config:`로 바꿀 수 있습니다.
부모의 `project: api` source와 child 자신의 source가 같은 파일을 가리킬 수 있지만,
각 설정이 별도의 규칙을 선언하면 그 설정의 규칙을 따릅니다. 부모 루트 밖에 선언된
subproject는 기본 `nearest` 탐색의 경계 밖이므로 거부합니다. 이 경우 child의
`--project` 소유 설정을 사용하거나 부모의 `lookup: root`·`config:`를 명시합니다.
[규칙 파일 선택](#어떤-sopsyaml을-쓰는가)을 참고하세요.

`edit`은 sops 편집 세션을 열며 `--json`을 지원하지 않습니다. 대화형 편집 화면은
제어 터미널로 연결하고 DVA의 stdout·stderr에는 자식 출력을 전달하지 않습니다.
제어 터미널이 없을 때는 화면 출력을 버리므로 자동 편집기를 사용할 수 있습니다. 편집기와 sops가 사용하는
임시 평문 파일의 수명은 해당 도구가 관리합니다. `reseal`은 평문을 DVA의 파일로 저장하지
않고 프로세스 사이로 전달하며, 새 암호문이 준비되면 원래 암호문을 원자적으로 교체합니다.
이 명령은 `config env`의 `env_file` 선택이나 평문 target을 변경하지 않습니다.

전송 대상은 두 가지입니다. `provider: github-actions`는 SOPS dotenv source를 현재
체크아웃의 GitHub Actions Secrets로 보내고, `provider: kubernetes`는 SOPS로 암호화한
k8s Secret YAML에서 선언한 키만 골라 dev 클러스터의 이름 붙은 Secret에 적용합니다.
kubernetes 대상은 `environment: dev` 선언이 필수이며, `kubeconfig`와 `context`도
명시해야 합니다 — 암묵적인 `KUBECONFIG` 환경변수는 사용하지 않습니다.

```yaml
secrets:
  sources:
    primeno1: {sops: deploy/secrets/dev/primeno1-api-secrets.yaml}
  targets:
    primeno1-api:
      provider: kubernetes
      environment: dev
      kubeconfig: ~/.kube/scripton-cluster
      context: scripton-cluster
      namespace: primeno1
      name: primeno1-api-secrets
      source: primeno1
      keys: {DB_PASS: db.password, REDIS_PASSWORD: redis.password}
```

```bash
dva secret push primeno1-api --dry-run   # 대상 Secret과 키 이름 확인, 미복호화
dva secret push primeno1-api             # 매핑된 키만 적용 (다른 키 보존, 예외는 docs/69)
dva secret status primeno1-api           # 존재 여부 + 키 이름 대조 (값 미포함)
```

소유 분할: DVA는 매핑한 키만 소유하고 chart는 `existingSecret`으로 같은 Secret을
참조합니다. stg/prd는 조작 허가가 아니므로 kubernetes 전송은 dev 클러스터만 지원합니다.
