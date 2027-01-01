# DVA 릴리스 로드맵

2026-10-08 정리 기준. 이 문서는 다음 릴리스의 목표·인수 기준을 소유한다.
현재 제공 기능과 플랫폼 제한은 [USAGE.md](USAGE.md#버전과-지원-범위), 제품 경계는
[PRODUCT.md](PRODUCT.md#product-boundaries)를 따른다.

## 다음 릴리스 목표

최신 소스의 구현을 지원 범위와 검증 증거가 명확한 공개 버전으로 전달한다.
최신 공개판과 개발 소스 버전은 [버전 기준](docs/versions.md)이 소유한다. v0.4.0
tag는 Release 없이 남았고 공개는 v0.4.1로 옮겼다([v0.4.1로 공개 전환](#v041로-공개-전환-2026-10-23)).

다음 공개 후보는 [런북](docs/52-manual-release-runbook.md)대로 source tip에서 만들며, 버전은
런북 1단계에서 그 tip에 확정한 `Version`이다. 2026-12-08 사용자가 동결된 v0.4.5 후보를
공개하지 않고 종료하기로 정했다(아래 기록). 기존 공개판을 재발행하거나 기존 태그를 이동하지
않는다. 후보 준비나 로컬 설치는 새 공개 릴리스가 아니며, 공개 tag·Release는 검토된 후보에
대한 별도 공개 인가 뒤 런북을 따른다. 아래는 [2026-12-22에 공개한 v0.6.0](#2026-12-22-v060-공개)의
인수 기준이며, 그다음 후보의 범위는 아직 정하지 않았다.

- 범위: v0.4.4 이후 CHANGELOG의 공개되지 않은 후보 섹션(0.4.5, 0.5.2, 0.5.3)과
  0.6.0의 변경이 모두 이 공개판에 처음 들어간다. 2026-12-22에 런북 1단계로 0.6.0을 확정했다.
  설정 키 제거와 `dva ci` 기본 동작 변경이 호환되지 않아 patch가 아닌 minor를 올린다.
- 릴리스 노트: [v0.6.0 노트](release-notes/v0.6.0.md)가 위 범위 전체를 다룬다.
  TASK-550의 `modes`·`default_mode`·`--mode` 제거([결정](decisions/501-modes-legacy-or-removed.md))와
  `dva config migrate` 이관 안내, 아래 2026-11-04 검토의 업그레이드 주의사항과
  [v0.4.5 후보 노트](release-notes/v0.4.5.md)의 알려진 제약을 포함한다.
- 검증: 독립 소스 리뷰 뒤 고정된 후보 SHA에서 전체 CI·hosted CI·비게시 `make release-check`,
  [로컬 macOS 검증](docs/ci-macos-local.md)과 로컬 설치 확인을 수행하고 결과를 delivery에 연결한다.

### v0.4.5 후보 준비

**미공개 종료(2026-12-08).** 이 절은 기록이다. 후보는 2026-11-05에 준비해 검증 기준선
`dcfcb43854ae0e538ffc46f0778d00617ae72c32`로 동결했지만 tag·Release를 만들지 않았다.
이후 source가 v0.5.0(TASK-550의 설정 제거)부터 0.5.x로 진행했고, 런북은 source tip에서만
공개하므로 동결 commit을 공개할 경로가 없어 사용자가 종료를 결정했다. 이 후보의 변경은
다음 공개 후보에 포함된다.

초기 준비 기준선은 `2e14bcc28646f12c003b880481849d957c0dcb4b`다. 2026-11-05 갱신은
TASK-585·TASK-575가 통합된 `bc690677834c65639a349b583fbb551027944c13`을 바탕으로
네 env 후속 수정을 후보에 포함한다. 최종 검증 SHA는 후보 동결 뒤 delivery 증거에 고정한다.
동시 통합된 `e97d7ffd26ad4be8daecee6f1da8d0650749d152`의 자체 개발용 `ci dev` 프로필도
포함한다. 명시적 base에 따른 보수적 패키지 선택이며 후보·공개 검증은 계속 full CI로 수행한다.
초기 후보의 macOS 미실행 수락은 이번 갱신의 검증 증거로 재사용하지 않는다.

- 범위: 기준 소스의 유지보수 변경과 진단·CI 선택 기능. 제거 결정을 실행하는 TASK-550은 제외한다.
- 업그레이드 안내와 알려진 제약은 [후보 릴리스 노트](release-notes/v0.4.5.md)가 소유한다.
- TASK-575의 네 항목은 TASK-585와 완료 리뷰로
  해결됐다. 과거 재현과 현재 경계는 [재현 기록](docs/env-warning-reproduction.md)에서 연결한다.
- 후보 검증은 독립 소스 리뷰 뒤 고정된 최종 SHA에서 전체 CI·hosted CI·비게시
  `make release-check`와 로컬 설치 확인으로 수행한다. 실행 receipt와 결과는 해당 delivery에 연결한다.
- 공개 tag·Release는 이 작업의 범위 밖이며, 검토된 후보에 대한 별도 공개 인가 후 기존 런북을 따른다.

### 다음 후보 범위 검토 — 2026-11-04

검토 기준 소스는 `c8a06bc5a175d978ac7f70b18690d498fe99b23d`다. 아래는 후보 준비를
위한 당시 권고 기록이다. 채택한 범위는 위 v0.4.5 후보 준비 절이 기록한다. 이 검토 자체는
후보 검증 완료나 공개 승인이 아니며, 변경 목록의 정본은 CHANGELOG다.

| 선택안 | 포함·이월 | 판단 |
|---|---|---|
| **권장: 다음 0.4.x 유지보수 후보** | 기준 소스의 Unreleased 변경 포함. TASK-550의 legacy 제거는 v0.5.0으로 이월 | 실행 실패·취소 전달과 진단 개선을 기존 설정 모델을 유지하며 전달한다. 버전 확정 시 기본 patch 정책에 따른 후보는 v0.4.5다. |
| v0.5.0 후보 | 위 변경에 TASK-550의 schema·CLI·문서 제거와 migration 검증 추가 | [승인된 제거 결정](decisions/501-modes-legacy-or-removed.md)을 실행한다. 제거 구현과 업그레이드 경로 검증이 추가로 필요하며 현재 소스를 그대로 공개할 수 없다. |

권고 근거는 기존 설정을 쓰는 사용자가 실행 결과를 올바르게 받도록 하는 수정과,
설정 모델 제거를 분리해 각 변경의 인수 기준을 명확하게 유지하는 것이다.
`modes`/`default_mode` 제거 여부를 다시 결정하는 것은 아니다. 제거 버전은 이미 v0.5.0으로
승인됐으며, TASK-550은 그 범위에서 실행한다.

**0.4.x 후보에도 업그레이드 주의사항이 필요하다.** 설정 제거를 이월한다는 의미이며,
행위 변화가 없는 교체판을 약속하지 않는다. 릴리스 노트에서 다음을 명시한다.

- readiness timeout·준비 실패가 경고 후 성공 대신 비0으로 종료한다. 기존 자동화는
  종료 코드를 무시하지 않고 실제 준비 실패를 처리해야 한다.
- `up`·`restart`·`stop`·`status`의 취소는 실패로 전달되며, 이미 수행·조회한 부분 결과가
  남을 수 있다. 취소가 서비스 전체의 원상 복구를 뜻하지 않는다. `down`의 기존
  best-effort 정리 정책은 이번 범위에서 바꾸지 않는다.
- 추가 진단으로 기존 설정의 `validate --strict`·`doctor --strict`가 실패할 수 있다.
  일반 경고와 실행을 막는 입력 오류를 구분하고, 명시적 예외는 실제 의도가 있을 때만 선언한다.
- `make install` 기본 목적지가 단일 경로 `~/.local/share/ce/bin`으로 바뀐다. 이전 경로의
  실행 파일을 자동 제거하지 않으므로 PATH에서 실행되는 사본을 확인한다.
- `fail_fast: false`는 명시적으로 선택할 때 독립 CI step을 계속 실행한다. 기본 fail-fast와
  실패한 의존 step의 건너뛰기, 전체 실패 결과는 유지한다.

v0.5.0 선택 시에는 여기에 `modes`·`default_mode`·`--mode` 제거와 plans 이관 안내를 더한다.
`config migrate`는 모든 mode를 자동 변환하지 않는다. `internal/config/migrate_modes.go`의
변환 가능 부분집합과 `migrate_report.go`의 `Left for you` 수동 분해 항목을 설명하고,
legacy schema 거부 뒤에도 migrate가 원문을 읽는 회귀 검증을 요구한다.

**TASK-575의 당시 검토와 후속 처리**

당시 정적 검토는 네 항목을 미완료로 보았으며 수락된 예외가 아니었다. 이후 fixture 재현과
TASK-585·TASK-575의 수정·독립 리뷰를 거쳐 위 갱신 범위에 포함했다. 당시 관찰과 증거는
[env 경고 재현 기록](docs/env-warning-reproduction.md)이 소유한다.

**이월과 후보 검증 순서**

1. TASK-538은 Singlepageweb 파일럿 체크아웃에서 두 작업·두 사이트의 대상 선택과
   소유권을 검증할 수 있을 때 재개한다. 이 장비에 파일럿이 없어 검증 완료로 처리하지 않는다.
2. CI verifier·공통 evidence 강화·doctor 부하 플레이크는 별도 후보로 유지한다.
   현재 실패가 재현됐다는 의미가 아니며 근거는 [CI 실패 분석](docs/ci-failure-analysis.md)에 둔다.
3. 선택된 버전·포함/이월을 확정한 뒤 Version·CHANGELOG 후보 섹션·릴리스 노트를 함께 고정한다.
4. 독립 리뷰 후 동일 후보의 `dva ci full`(long run: agents do not run; idle/CI/user only), hosted CI와 비게시 `make release-check` 결과를
   연결한다. 기존 소스 CI 성공은 새 후보의 산출물·설치·공개 검증을 대신하지 않는다.
5. 후보 검증과 공개 인가가 갖춰지면 [수동 공개 런북](docs/52-manual-release-runbook.md)의
   preflight·공개·postflight를 따른다. 이 검토에서는 tag·Release를 만들지 않는다.

### 유한 OCI CI 단계 (v0.4.3 공개)

- devenv ISSUE-091의 고정 fixture 실행을 위해 `ci` 안의 일회용 Docker/Linux cgroup-v2 단계를 구현했다.
- DVA가 입력·수명 주기·결과를 소유하고, kernel/Docker가 자원 격리를 소유한다.
  기존 장기 Docker/Compose 서비스나 범용 shell supervisor를 추가하지 않는다.
- image/입력 고정, 실제 제한 확인, bounded capture, CID·label 기반 정리와 실패 증거를 수용 기준으로 둔다.
- native CI 호환성을 유지하며 실제 kernel 수용 검사 전에는 host 지원 완료로 표시하지 않는다.
- macOS 네이티브 진단과 외부 SIGKILL 뒤 자동 복구는 이번 지원 범위에 포함하지 않는다.
  정본: [유한 OCI CI 단계](docs/ci-oci-steps.md).

## 단계와 완료 기준

| 순서·우선순위 | 작업 | 완료 기준 | 상태 |
|---|---|---|---|
| 1 · P1 | 현재 상태 문서 정합화 | 공개판·소스 구분, 지원표, named plan 빠른 시작, 문서 게이트와 독립 리뷰 | 완료 — 도입 커밋의 검증 기록 참조 |
| 2 · P1 | 릴리스 범위 확정 | 목표 버전·포함/이월·호환성 주의사항과 변경 내역 대조 | 완료 — 범위 대조·독립 리뷰 기록 보존 |
| 3 · P1 | 후보 검증 | 동일 후보 소스에서 아래 검증 범위의 결과와 미실행 항목을 기록 | 완료 — [v0.4.2 후보 검증과 공개](#2026-10-24-v042-후보-검증과-공개) |
| 4 · P1 | 공개와 설치 확인 | 기존 런북의 preflight·공개·postflight 성공, 설치 문서 버전 갱신 | 공개 완료(v0.4.2, 2026-10-24) — USAGE.md·README.md 설치 문서 갱신 |

단계 3부터는 검증 대상 소스, 선행 조건, 실행 명령과 필요한 실환경 검증을 기록한다.
전체 완료는 네 단계의 인수 기준 충족으로 판정한다.

## v0.4.0 후보 범위

이 절은 v0.4.0 tag 당시의 범위 기록이다. v0.4.1의 추가 범위는
[v0.4.1로 공개 전환](#v041로-공개-전환-2026-10-23)을 따른다.

기능의 상세 목록은 [CHANGELOG](CHANGELOG.md)의 0.4.0 후보 섹션, OS·런타임 지원표는
[USAGE.md](USAGE.md#버전과-지원-범위)를 따른다.

- **포함**: 기준 소스에 구현된 사용자 기능·수정과 그에 필요한 생성물·내부 정리.
  대조 중 누락됐던 `config env reseal`과 검증 보완도 변경 내역에 반영한다.
- **이월**: 아래 선택적 확장. 새 요구가 없다면 이번 후보의 필수 조건에 추가하지 않는다.
- **버전 선택**: TASK-500의 승인된 범위 결정이
  다음 후보를 v0.4.0으로 정했다. 이 후보는 그 owner 결정을 실행하며, 이번 metadata
  delivery가 새 호환성 판단을 추가하지 않는다. 저장소의 별도 SemVer 보증을 새로 선언하는
  것은 아니며, source-only TaskChain 연동은 제품 경계 밖으로 남긴다.
  `Version`·설치 안내·정식 CHANGELOG 버전 섹션은 검증할 릴리스 후보 commit에서 함께
  갱신한다. 지금의 0.3.0 소스 빌드를 공개 v0.4.0으로 취급하지 않는다.

범위 확정은 공개 가능한 후보 commit의 검증 완료가 아니다. 단계 3에서 최종 후보 SHA를
고정하고 로컬·호스팅·산출물 검사 결과를 연결한다. 기존 실행 증거는 입력·도구·지원 조건을
대조해 유효한 부분을 재사용하고, 외부 상태 변경은 새 증거를 만들 목적으로 반복하지 않는다.
실환경 추가 확인은 이번에 바뀐 외부 연동에 한정하며 14개 backend 전체 재검증을 요구하지 않는다.

## 후보 준비 기준선 (2026-10-14)

후보 내용의 기준선은 `3bbe76c7cba95764a752dbdc3e3e2dbae4c5af5b`이다. 이 SHA는 공개
`v0.3.0` tag의 `629c34c1fe7359dc515a9090a8abbf6444beca71` 이후 범위와
`ci.profiles.<name>.tool_jobs` 변경을 포함한다. 이 문서 변경은 기준선 범위에 자동으로
포함되지 않는다.

이번 후보 metadata delivery는 기준선을 ancestor로 하는 clean commit에서 `Version` 0.4.0,
날짜가 있는 CHANGELOG 0.4.0 섹션, 검토 가능한 `release-notes/v0.4.0.md`를 함께 고정한다.
그 commit의 전체 SHA와 release-notes SHA-256을 단계 3 증거에 기록한다.
`MinScaffoldVersion`은 후보 범위에서 판단하지 않아 유지한다.
이 delivery에는 후보 내용을 바꾸지 않는 CI fixture 환경 격리도 포함한다.

이 metadata는 공개·설치 완료를 뜻하지 않는다. 단계 3의 `dva ci full`, hosted CI와
GoReleaser snapshot을 같은 candidate SHA에서 확인한 뒤에만 preflight를 준비한다.
tag·Release 생성, 설치와 외부 installer의 pin·selector 배포는 별도 승인 단계이며,
installer source가 전달됐다는 사실만으로 runtime 배포나 pin 갱신을 주장하지 않는다.

## 후보 검증 범위

### 2026-10-14 확인된 후보 증거

검증 대상은 `6c37f680d8dd36bbcbb38cf018d03c667054ffef`, tree는
`33499757e7849031c2803f357e258ec162ef86fb`다. 릴리스 노트 SHA-256은
`72c7d427a02a3dcc4a363a7486ec0dacccc659a19e0270a5575d2fb110e6d952`다.

같은 commit의 격리된 review worktree에서 `dva ci full` receipt
`1f7bb17f14a5a4a642d4a9e8f1f9ea40`은 9단계 모두 성공했다. 원시 receipt와 log는
소유 gzh-cli-devbox의 `tmp/dva-project-tooling-evidence-20261014/release-candidate/`에
보존한다. 비게시 `make release-check`도 같은 commit에서 종료 코드 0이며
6개 archive와 checksum을 검증했다. source 전달·push·작업 자원 회수는 DONE이다.

Hosted CI `38533431297`과 `38533156427`은 Linux/macOS 환경 검사·lint·commit 검사·
GoReleaser snapshot은 성공했지만 `test`가 cancelled로 종료됐다. 이 결과는 전체
hosted PASS가 아니며, 취소를 코드 실패로 단정하지 않는다. 필요한 hosted 테스트
확인과 이번에 바뀐 외부 연동의 명시적 실사용 증거가 남는다. 태그·공개·설치·
외부 installer pin 갱신은 실행하지 않았다.

두 취소는 job deadline 부근에서 발생했으며, 선언된 30분 job 예산의 자동 취소와
일치한다. 마지막 테스트 이름만으로 멈춘 하위 프로세스를 특정하지 않는다.
개별 test job 재실행과 전체 workflow 재실행을 요청했지만 현재 인증에서 거절됐다.
전체 요청의 오류는 `Resource not accessible by personal access token`이며, 기존
run attempt는 1로 유지됐다. 이 상태를 재실행 성공으로 기록하지 않는다.
원본 job 로그와 재실행 차단 증거는 같은 소유 devbox의
`tmp/dva-project-tooling-evidence-20261014/hosted-followup/`에 보존한다.
지원되는 재실행에 필요한 Actions write 권한은 별도 인증 준비 사항이며, 이번
변경에서 token·인증 설정·job timeout·워크플로 구조를 바꾸지 않았다.
hosted test 재확인과 인증 준비는 ISSUE-515가
추적해 fixed로 해결됐다. 해결은 이 후보의 hosted 결과를 대신하지 않는다.

### 2026-10-21 실사용 검증

이번 릴리스에서 바뀐 외부 연동을 `6911d747` 빌드로, 일회용 자원(임시 age 키, 일회용 kind
클러스터와 전용 kubeconfig)에서 검증했다. 원시 로그와 요약 `REPORT.md`는 이 저장소의
gitignore된 `tmp/release-v0.4.0-real-use-20261021/`에 보존한다.

- 통과: `config env reseal`(실패 경우마다 원본 보존), Kubernetes Secret dry-run·매핑 키만
  전송·ambient `KUBECONFIG` 무시·null 값과 잘못된 이름·`stg` 거부, doctor command의 cwd·
  종료 코드·timeout·프로세스 그룹 종료, CI `tool_jobs` 지정·계산·상속과
  `RUST_TEST_THREADS=1`.
- 발견과 처리: `dva config validate`의 kubernetes 목적지 거부는
  ISSUE-528, client-side apply의 미선언 키
  삭제와 annotation 값 복사는 ISSUE-529로
  수정했다. 529의 server-side apply는 kind에서 재검증했고, client-side `kubectl apply`로 쓴
  키가 지워지는 남은 한계는 [전송 계약](docs/69-kubernetes-secret-target.md)에 기록했다.
  신호 종료 doctor 결과(ISSUE-530)와 입력 0개
  attestation(ISSUE-531)은 low로 등록하고
  이번 후보에서 고치지 않는다.
- 범위 결정: Cloudflare Access `tunnel:`의 실제 터널 개통·종료는 계정 인가가 필요해 이번
  후보에서 검증하지 않는다. 인증 판정과 프로세스 수명주기의 fixture 테스트, 실제 cloudflared의
  만료 토큰 판정과 `dva doctor` 보고(ISSUE-488)가
  기존 증거이며, 이 제한을 [지원표](USAGE.md#버전과-지원-범위)·CHANGELOG·릴리스 노트에 명시했다.

v0.4.0 최종 후보(`8e8f8499`)의 `dva ci full`·hosted CI·snapshot 결과는 같은 tmp 증거 디렉터리의
`06-candidate-8e8f8499/`에 남았고, 그 후보는 공개되지 않았다. v0.4.1 후보의 결과는
[단계 4 기록](#2026-10-23-v041-후보-검증과-공개)에 직접 기록했다.

- 로컬: 선언된 `dva ci full`의 모든 단계 성공. run ID, 소스 입력, 실행 환경을 기록한다.
- 호스팅 CI: 같은 후보의 Linux/macOS 검사와 GoReleaser snapshot 결과를 확인한다.
  로컬 full 성공만으로 이 매트릭스가 통과했다고 표시하지 않는다.
- 실제 사용: 이번 릴리스에서 바뀐 외부 도구 경로를 명시적인 개발용 대상에서 검증한다.
  시작·상태·실패·정리를 관찰하고, fixture 검증과 실제 외부 서비스 검증을 구분한다.
  외부 쓰기·인증이 필요한 검증은 대상과 실행 권한을 확보한 별도 작업에서 수행한다.
- 공개: [수동 릴리스 런북](docs/52-manual-release-runbook.md)의 결과와 산출물 확인을 남긴다.
  실행 명령·태그·자격 증명 절차는 이 문서에 복사하지 않는다.

실패는 수정하거나, 지원 약속을 바꾸는 명시적 범위 결정으로 처리한다. 검사 누락을
성공으로 기록하지 않는다.

## v0.4.1로 공개 전환 (2026-10-23)

v0.4.0 tag(`8e8f8499`)를 push한 뒤의 publish에서 GoReleaser의 Release 생성이 403으로
거부됐다. GoReleaser가 보낸 `target_commitish` 때문에 Release API가 tag를 만들게 되는데,
`.github/workflows/`를 바꾼 commit에 tag를 만들려면 Workflows write가 필요했기 때문이다.
사용자는 그 권한을 release 자격(org App installation)에 주지 않기로 했다. Workflows write가
있으면 workflow 파일을 바꿔 Actions secret에 접근하는 코드를 실행시킬 수 있기 때문이다. 대신 사람이 tag를 먼저 push하고 GoReleaser는 그 tag에
Release만 만들도록 바꿨다(TASK-532). 공개된 tag는 이동하지 않으므로 v0.4.0 tag는 Release
없이 두고, 그 뒤의 수정과 함께 v0.4.1로 공개한다. 그때 생긴 draft release는 삭제했다.

- v0.4.0 이후 포함: TASK-532의 tag 선행 공개, `dva ci --subproject`(ISSUE-523), CI receipt의
  측정 commit(ISSUE-521)과 입력 0개 attestation(ISSUE-531), doctor command의 종료
  신호(ISSUE-530). 위 실사용 검증 절에서 이월로 적은 530·531도 이 범위에서 고쳤다.
- 단계 3의 후보 검증과 단계 4의 공개 확인은 v0.4.1 후보 commit을 대상으로 다시 기록한다.
  v0.4.0 후보 commit의 증거는 v0.4.1 후보를 대신하지 않는다.

### 2026-10-23 v0.4.1 후보 검증과 공개

후보는 `addb2af975ad8fbee6f07769760685cc594d264e`(tag 시점의 master tip, `v0.4.1` tag)다.

- 로컬: `dva ci full` run `084cfecbf713bb6d1b12f6222f571b5f`가 9단계(format·docs·vet·lint·
  test·build·integration·skill-dogfood·commit-subjects) 모두 성공했다(2m15s, macOS arm64).
  receipt attestation은 시작·종료 입력이 같고 commit이 후보와 같으며 `dirty: false`다.
  receipt는 실행 장비의 `~/.local/state/sb/dva/ci/084cfecbf713bb6d1b12f6222f571b5f.json`에만 있고
  저장소에 보존하지 않았다. 실행 root였던 release-prep worktree는 정리됐다.
- 호스팅 CI: 같은 commit의 master push run `39912353702`가 성공했다. lint·test·commit-subjects,
  ubuntu·macOS의 config-env-platform 네 job, `goreleaser-snapshot`이 모두 성공이다.
- 실제 사용: v0.4.0 이후 바뀐 외부 도구 경로는 TASK-532의 공개 절차뿐이며, 아래 공개 자체로
  검증했다. `ci --subproject`·receipt commit·attestation·doctor 신호 변경은 외부 서비스 경로가
  아니라 회귀 테스트로 검증했다. v0.4.0 후보의 [실사용 검증](#2026-10-21-실사용-검증)은
  v0.4.1 commit에서 다시 실행하지 않았다.
- 공개: 사람이 `v0.4.1` tag를 후보 commit에 push한 뒤 [런북](docs/52-manual-release-runbook.md)의
  preflight·GoReleaser 공개·postflight를 Contents write 릴리스 자격으로 실행했다. postflight가
  원격 tag identity와 7개 자산을 확인했다. Release는 draft·prerelease가 아니며 공개 시각은
  `2026-10-23T08:29:13Z`다. Workflows write 없이 tag 선행 공개가 끝난 첫 실측이다.
- 설치 확인: 작업 시스템의 설치본을 바꾸지 않고 임시 디렉터리에서 확인했다.
  `dva_darwin_arm64.tar.gz`는 `checksums.txt` 대조가 OK이고, 그 바이너리의 `dva version`이
  `0.4.1`과 후보 commit을 보고한다. `go install …/cmd/dva@v0.4.1`도 `0.4.1`을 보고하지만
  commit은 `dev`다(ISSUE-533).
  다른 OS archive는 실행하지 않았다.

## v0.4.2 범위 (2026-10-24)

v0.4.2는 patch 릴리스다. 포함은 ISSUE-533 수정 하나다: ldflags 없는 빌드의 `dva version`이
build info로 commit을 보고하고 `--json`이 `commit_source`를 준다. ce-devenv TASK-040이
checkout 안 `go install ./cmd/dva` 설치본의 commit 확인에 이 수정을 기다린다. 열린
ISSUE-534(`ci --subproject`의 무관한 import 해석)는 고쳐지지 않아 이월한다. 공개 동작 제거나
비호환 변경이 없으므로 patch를 올린다. 단계 3·4의 증거는 v0.4.2 후보 commit에서 다시
기록하며 v0.4.1 증거가 대신하지 않는다.

### 2026-10-24 v0.4.2 후보 검증과 공개

후보는 `787cc59ae631aa98bf541ac91c42de71e1d64cef`(tag 시점의 master tip, `v0.4.2` tag)다.

- 로컬: `dva ci full` run `a87ce3ad604507a15b371b168d76d901`이 9단계(format·docs·vet·lint·
  test·build·integration·skill-dogfood·commit-subjects) 모두 성공했다(2m20s, macOS arm64).
  receipt attestation은 시작·종료 입력이 같고 commit이 후보와 같으며 `dirty: false`다.
  receipt는 실행 장비의 `~/.local/state/sb/dva/ci/a87ce3ad604507a15b371b168d76d901.json`에만 있고
  저장소에 보존하지 않았다. 실행 root였던 release-prep worktree는 정리됐다.
- 호스팅 CI: 같은 commit의 master push run `39978102999`가 성공했다. lint·test·commit-subjects,
  ubuntu·macOS의 config-env-platform 네 job, `goreleaser-snapshot`이 모두 성공이다.
- 실제 사용: v0.4.1 이후 변경은 `dva version`의 commit 보고뿐이고 외부 서비스 경로가 없다.
  회귀 테스트와 아래 설치 확인으로 검증했으며 [실사용 검증](#2026-10-21-실사용-검증)은
  다시 실행하지 않았다.
- 공개: 사람이 `v0.4.2` tag를 후보 commit에 push한 뒤 [런북](docs/52-manual-release-runbook.md)의
  preflight·GoReleaser 공개·postflight를 Contents write 릴리스 자격으로 실행했다. postflight가
  원격 tag identity와 7개 자산을 확인했다. Release `422049540`은 draft·prerelease가 아니며
  공개 시각은 `2026-10-23T16:12:18Z`(KST 2026-10-24)다.
- 설치 확인: 작업 시스템의 설치본을 바꾸지 않고 임시 디렉터리에서 확인했다.
  `dva_darwin_arm64.tar.gz`는 `checksums.txt` 대조가 OK이고, 그 바이너리의 `dva version`이
  `0.4.2`와 후보 commit을, `--json`이 `commit_source: ldflags`를 보고한다.
  `go install …/cmd/dva@v0.4.2`는 `commit: unknown (module v0.4.2)`와 `commit_source: module`,
  `module_version: v0.4.2`를 보고한다. 다른 OS archive는 실행하지 않았다.

## 비교안 동시 실행 채택 — 2026-11-06

사용자가 A/B/C/D 비교안을 격리해 동시에 실행하는 기능을 채택했다. 설계와 결정 기록은
[비교안 동시 실행 설계](docs/75-variant-comparison-design.md)가 소유한다. 아직 구현되지 않았다.
공개 버전은 따로 고정하지 않으며, 각 카드는 완료되어 통합된 뒤 처음 만드는 후보에 들어간다.

| 순서 | 카드 | 인수 기준 요지 |
|---|---|---|
| 1 | TASK-589 | `compare` 선언 검증: 엔트리 분할, 포트 목록 길이, 고정 `project_name:` 충돌을 실행 전에 거부 |
| 2 | TASK-590 | 실행 기록과 snapshot 생성·회수: detached 생성, dirty 회수 거부, stale 기록 보고 |
| 3 | TASK-591 | snapshot 모드 `up`·`status`·`down`: 일부 실패 보존, 재호출 안전, 기계 출력 |
| 4 | TASK-592 | worktree 모드: provider ID로 기존 worktree 선택, 생성·삭제 안 함, 미리보기 워크플로우 파일럿 |
| 5 | TASK-593 | config 모드: 비교안별 pid·compose 이름 분리, 체크아웃 내 빌드 상태 충돌 거부 |

각 카드는 독립 리뷰와 해당 모듈 검사를 통과해야 완료한다. 지원 표시는 USAGE.md에
구현과 회귀 검증이 들어간 뒤에만 한다.

## 이슈 트래커 연동 채택 — 2026-12-07

사용자가 CI 실패·validate·doctor 문제를 이슈로 보내고 연결된 이슈 상태를 읽는 기능을
채택했다. DVA는 특정 트래커나 CE에 의존하지 않으며, 설계와 결정 근거는
[이슈 트래커 연동 설계](docs/76-issue-tracker-design.md)가 소유한다. TASK-647의 설정·검증·
`dva tracker preview`와 TASK-648의 엔진·`command` 어댑터·`dva tracker check`는 구현되어 리뷰 중이고,
트래커에 쓰는 명령은 아직 없다.

공개 버전은 따로 고정하지 않는다. 릴리스는 source tip에서 만들고 버전은 기본 patch 정책을
따르므로, 각 카드는 완료되어 통합된 뒤 처음 만드는 후보에 들어가고 CHANGELOG Unreleased에
기록된다. 어느 후보도 이 연동의 완료를 기다리지 않는다. 각 카드는 구현과 회귀 검증을 갖춘
명령만 USAGE.md에 문서화하므로, 후보에 든 slice는 그 범위대로 공개된다.
PRODUCT.md의 기능 줄은 CI 실패 보고를 구현하는 TASK-650이 추가한다.
다른 버전 정책이 필요하면 별도 owner 결정으로 정한다.

| 순서 | 카드 | 인수 기준 요지 |
|---|---|---|
| 1 | TASK-647 | `tracker` 스키마·검증, fingerprint·redaction, 네트워크 없는 `dva tracker preview` |
| 2 | TASK-648 | 어댑터 계약, dedupe 엔진, `command` 어댑터, `dva tracker check` |
| 3 | TASK-649 | GitHub·GitLab 내장 어댑터, self-hosted `base_url`, 토큰 비노출 |
| 3 | TASK-650 | `dva ci --report`, receipt `tracker` 필드, 판정 불변 |
| 3 | TASK-651 | `dva validate --report`, `dva doctor --report` |
| 3 | TASK-653 | Jira Cloud·Data Center 어댑터 |
| 3 | TASK-654 | CE·bd·task_manager용 `command` 설정 예시 |
| 4 | TASK-652 | `dva tracker status`, `dva ci status --with-tracker` |

순서 3의 카드는 TASK-648 뒤에 서로 독립이다. TASK-652는 TASK-650이 receipt에 남긴
`tracker` 필드를 읽으므로 TASK-650 뒤다. 각 카드는 독립 리뷰와 해당 모듈 검사를
통과해야 완료하며, 지원 표시는 USAGE.md에 구현과 회귀 검증이 들어간 뒤에만 한다.

## 선택적 후속 후보

아래는 다음 릴리스의 필수 신규 기능이 아니다. 사용자 요구와 지원 비용을 검토해
채택할 때 범위와 인수 기준을 확정한다. 그 전에는 미지원 상태를 문서에서 유지한다.

| 우선순위 | 후보 | 채택 시 인수 기준 |
|---|---|---|
| P3 | Skaffold 상태 관측 보완 | 실제 상태와 조회 실패를 구분하거나, 제한 지원 계약을 유지하기로 결정 |
| P3 | 추가 에이전트 런타임 deny | 실제 런타임의 정책 형식 확인, 설치·삭제·우회 한계 검증 |
| P3 | Windows 기능 확대 | 필요한 기능을 먼저 선정하고 해당 플랫폼에서 lifecycle·취소·정리 검증 |

`modes`/`default_mode`는 v0.5.0에서 제거한다 (`decisions/501-modes-legacy-or-removed.md`). 스키마 거부와 마이그레이션 검증은 별도 변경으로 다룬다.
파일 길이만을 이유로 한 코드 분할과 프로덕션 운영 기능은
이 정리 작업에 포함하지 않는다.

## 독립 root CI 구성 구현 범위 — 2026-10-27

SOUL의 실행 수명주기 책임과 child-owned 검사 경계를 적용해, native step의 명시적
독립-root child CI 구성을 TASK-537의 미공개 소스에 구현했다. 기본 중첩 거절을 유지하며
OCI 내부 구성·remote 실행·운영 배포는 포함하지 않는다. 이후 v0.4.3으로 공개했다.
정확한 설정·토큰·취소·결과·수용 기준의 정본은
[독립 root CI 구성 계약](docs/ci-child-composition-proposal.md)이다. lock_state와
multi-level cleanup의 리뷰·실제 프로세스 관측은 [검증 기록](docs/ci-child-composition-evidence.md)에 둔다.
소스 통합·설치·소비자 gate와 공개 릴리스는 각각 확인한 뒤 채택한다.

## 2026-12-22 v0.6.0 공개

v0.6.0(`2026-12-22T14:54:36Z`)은 사람이 [런북](docs/52-manual-release-runbook.md)으로 공개한 final Release이며
asset 7개를 담는다. 후보와 tag commit은 `1fb30b4decf81001a2efb1407cb8562179c425a6`(tag 시점의 develop tip)이다.
범위와 업그레이드 안내는 [릴리스 노트](release-notes/v0.6.0.md)에 있다. postflight가 통과했고, 공개된 darwin arm64
archive가 checksum과 일치하며 0.6.0을 보고했다. 다른 OS archive는 실행하지 않았다.

## 2026-11-02 v0.4.3·v0.4.4 공개

v0.4.3(`2026-11-01T16:55:42Z`, KST 2026-11-02)과 v0.4.4(`2026-11-02T01:29:33Z`)는 사람이
[런북](docs/52-manual-release-runbook.md)으로 공개한 final Release이며 각각 asset 7개를 담는다. v0.4.4 후보는
`c085bc3f26e586343433d3b9c0347032193eda19`(tag 시점의 master tip)이고 hosted CI가 성공했다.
v0.4.4는 `env_file` 경로 오류와 `dva provision`의 `env_file` 실패 중단을 담은 patch이며 범위는
[릴리스 노트](release-notes/v0.4.4.md)에 있다. 공개 뒤 asset 수와 tag commit을 다시 확인했고, darwin arm64 archive와
`go install …/cmd/dva@v0.4.4`가 0.4.4를 보고했다. 다른 OS archive와 `$HOME`에 쓰는 설치 단계는
실행하지 않았다.
