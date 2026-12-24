# DVA의 표준 CI 계약

DVA는 제품 저장소가 채택한 `standard` CI 계약을 설정 검증, 명령 조회, 계획과 실행 결과에
적용한다. 이 문서는 DVA 사용자에게 필요한 계약을 자체적으로 설명한다. 계약 정의 리비전은
`e0dae66f418d762b826f332ea1b2ee8048139eab`이며 DVA가 JSON을 내장하므로, 사용이나 설정
검증에 engineering-definer 저장소나 네트워크 접근이 필요하지 않다.

## 설정

`ci.contract: standard`를 선언하면 다음 네 진입점을 모두 `ci` 바로 아래에 선언한다.

| 진입점 | 목적 | 의미 |
| --- | --- | --- |
| `dev` | 편집 중 빠른 피드백 | 개발 중 빠른 검사를 실행한다. |
| `commit` | 커밋 후보 검증 | 다음 커밋에 포함할 변경을 검사한다. |
| `integrate` | 통합 후보 검증 | 통합 대상에 비춘 후보를 검사한다. |
| `full` | 전체 품질 게이트 | 제품이 정의한 전체 검사 범위를 실행한다. |

네 진입점은 서로 자동 포함하지 않는다. `full`도 모든 선택 프로필을 호출하지 않는다.
제품은 각 진입점의 검사 범위, 실행 예산, 선행 조건과 실행 정책을 선언한다.

검사 본문은 `ci.checks`에 이름으로 등록하고, 진입점과 선택 프로필의 단계에서 `uses`로
참조할 수 있다.

```yaml
ci:
  contract: standard
  checks:
    lint:
      run: make lint
    unit:
      run: make test-unit
  dev:
    steps: [{uses: lint}]
  commit:
    steps: [{uses: lint}, {uses: unit}]
  integrate:
    steps: [{uses: lint}, {uses: unit}]
  full:
    admission: {mode: when-policy-configured, class: heavy, priority: background, wait_timeout: 5m}
    steps: [{uses: lint}, {uses: unit}]
  profiles:
    quick:
      kind: test
      steps: [{name: smoke, run: make smoke}]
```

기존 `steps: [{name, run}]` 형식도 쓸 수 있다. `uses`는 같은 설정의 check 하나만
참조한다. check 정의는 다른 check나 프로필에 의존하지 않으며 `name`, `depends_on`,
`uses`를 직접 포함할 수 없다. 호출 단계는 `depends_on`으로 실행 선행 관계를 선언한다.
참조 위치에서는 실행 명령이나 check 설정을 덮어쓸 수 없다.

DVA는 병합된 설정을 검증한다. 필수 진입점 누락과 빈 단계, 필수 이름을 재정의하는 선택
프로필, 존재하지 않는 check, 순환·중복 단계와 잘못된 의존성을 실행 전에 거부한다.
표준 계약 표시가 없는 `dev`, `commit`, `integrate`, `full`, `checks` 필드는 오류다.
기존 `ci.profiles` 전용 설정은 표준 계약을 채택하지 않고 계속 사용할 수 있다.

권장 검사 이름은 공통 정본에서 조회한다. `unittest`에서 `unit`, `int-test`에서
`integration`, `end-to-end`에서 `e2e`, `type-check`에서 `typecheck`을 제안한다.
DVA는 이름을 자동 변경하지 않는다. 사용하지 않는 check와 동일한 check 정의는 경고한다.

## 전체 검사 예약과 manifest

비동기 대기열에 표준 `full`을 제출하려면 `ci.full.admission`을 직접 선언한다. 기존
프로필 전용 설정의 실행 의미는 바뀌지 않는다. 위 예시의 `when-policy-configured`는 자원
정책이 없는 장비에서도 직접 `dva ci full` 실행을 허용하지만, 대기열 제출에는 실행 장비의
자원 정책이 필요하다. 대기열로 실행할 때 `wait_timeout`은 입장 대기 예산이고 profile `timeout`은
입장한 뒤의 검사 실행 예산이다. 관리형으로 직접 실행하는 `full`은 다르다. profile `timeout`이 전체
한도이며 입장 대기도 그 안에 들어간다. 직접 실행의 시간 규칙은 [관리되는 직접 실행](ci-device.md)을 따른다.

제품 루트에서 `dva ci full --plan --json`의 `profile.admission`을 확인한다. 이것이 제품의
선언이며, DVA가 직접 실행용으로 보완할 수 있는 `dispatch.admission`은 대기열 제출 요건을
대신하지 않는다. `dva manifest --json`은 명시된 값을 `ci_profiles.full.admission`에 표시한다.
예약 접수나 대기는 성공 증거가 아니다. 자원 정책, 대기열과 결과 해석은
[로컬 자원 입장](ci-resource-admission.md), [CI 대기열](ci-queue.md),
[비동기 CI 요청](ci-queue-requests.md)을 따른다.

## 명령 조회와 계획

```bash
dva ci --list --json
dva ci dev --plan --json
dva manifest --json
```

`ci --list --json`은 프로젝트 환경을 활성화하거나 검사를 실행하지 않는다. 반환 값은
`dva-ci-list/1`이며, 표준 계약 채택 시 `contract`, `contract_revision`,
`required_entrypoints`, `optional_profiles`, `checks`, `standard_definition`을 포함한다.
`standard_definition`은 내장된 권장 이름과 별칭의 JSON이다. 이 목록 명령은 JSON 출력을
요구하며 프로필 이름이나 실행·계획 플래그를 받을 수 없다.

`dva manifest --json`에도 `ci_contract`, `ci_contract_revision`,
`ci_required_entrypoints`, `ci_entrypoints`, `ci_checks`가 표시된다. `ci_entrypoints`는
각 필수 진입점의 이름, 목적, 설명과 자동 포함 관계를 제공한다. `ci_profiles`는 필수
진입점과 선택 프로필 모두의 참조를 확장한 실행 단계로 채운다. `ci_entrypoints`는 manifest
스키마 `1.15`에서 추가됐고, 현재 스키마 `1.16`에는 `config_freshness`가 추가돼 있다.

manifest 스키마 `1.16`은 최상위 `config_freshness`를 추가한다. 이 객체는 설정 파일의 내용을
출력하지 않고, `config_file`과 `project_dir`를 기준으로 한 상대 경로 및 원본 바이트 SHA-256만
표시한다. 파일 목록은 root 설정, `.sb/dva/`의 바로 아래 regular lowercase `.yml` 파일, 존재하는
override를 포함한다. 참조되지 않은 module 후보도 포함해 후보 파일의 추가·삭제를 감지한다.
`.sb/dva` 디렉터리와 정확한 override 경로는 파일이 없어도 `probes`에 기록한다.

`digest`는 `algorithm` 값인 `sha256-path-nul-sha256-lf-v1`로 계산한다. UTF-8 경로 바이트순으로
정렬한 각 파일마다 `경로 + NUL + 소문자 16진 SHA-256 + LF` 바이트를 이어 붙이고, 전체를
SHA-256으로 해시한다. 예시:

```json
{
  "schema": "dva-config-freshness/1",
  "config_file": "dva.yml",
  "status": "complete",
  "algorithm": "sha256-path-nul-sha256-lf-v1",
  "digest": "a42b489f1893eda4b3385936f35c563dbeb2689d5b039deed71e3465dc114e5a",
  "files": [
    {"path": ".sb/dva/ci.yml", "sha256": "387cc3057391f3b224f741472e0b1271fe31507d89b3ee89adf4aadc5ddbb244"},
    {"path": "dva.yml", "sha256": "b79e7e6df3ba5805d42eabaaef480c5447996e1bd9c7111545fbc4288f4b1b0b"}
  ],
  "probes": [
    {"path": ".sb/dva", "kind": "directory", "present": true},
    {"path": "dva.override.yml", "kind": "file", "present": false}
  ]
}
```

`status: partial`은 project 경계나 입력 파일을 안전하게 확인할 수 없거나, 설정을 읽은 뒤
manifest 생성 전에 root/module/override 입력이 바뀌었을 때 반환한다. 이때 `digest`와 `files`는
생략하고, `reason`에는 안정된 원인 코드만 기록한다. 기존 1.14/1.15 및 legacy manifest 소비자는
`config_freshness`가 없는 입력도 계속 읽을 수 있다.

```json
{
  "schema": "dva-config-freshness/1",
  "config_file": "dva.yml",
  "status": "partial",
  "reason": "loaded_input_changed_since_load"
}
```

`--plan --json`은 `contract_revision`, `entrypoint`, `scope`와 확장된 `profile`을
제공한다. `profile_sha256`은 확장된 실행 단계와 정책을 기준으로 계산한다. 계획 조회는
실행 결과가 아니다.

## 실행 결과와 호환성

표준 계약으로 실행한 결과와 저장 receipt에는 `contract`, `contract_revision`,
`entrypoint`, `scope`, `satisfied`가 들어간다. 전체 진입점 실행은 `scope: full`이다.
`--step` 또는 대상 선택은 `scope: partial`, `satisfied: false`를 기록한다. 전체 실행도
실패하거나 모든 단계가 조건으로 생략되면 `satisfied`가 false다. 부분 결과나 누락된
증거를 필수 진입점 통과로 처리하지 않는다.

기존 receipt는 새 필드가 없어도 읽힌다. DVA의 필드 불허 정책은 모든 CI 상태 파일에서
동일하며, 새 필드는 기존 소비자가 모르는 JSON 필드로 남는다. 제품 소비자는 계약 리비전,
요청 진입점, 대상과 입력의 일치 여부, 성공 상태, 전체 범위와 `satisfied: true`를 함께
확인해야 한다.

기존 Pipechain 자동 재사용 응답은 서명된 체크 결과만 포함하며, 표준 계약의 진입점과
`satisfied` 증거를 입증하지 못한다. 표준 계약에서는 자동 재사용을 건너뛰고 선언된 프로필을
로컬에서 실행한다. 이 경로는 Pipechain 빌드를 자동 제출하지 않는다. `submit-pipechain`도
표준 증거를 만들지 않으므로 표준 계약 설정에서는 거부된다. 별도 `reuse` 명령의 응답 역시
표준 진입점 receipt가 아니다.
