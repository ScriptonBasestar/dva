# Pipechain 실행 결과 재사용

`dva ci full --plan --json`의 `dispatch.execution_location`은 DVA가 호출된
호스트에서 실행을 조정한다는 의미다. 각 단계의 실제 실행 환경은 다를 수 있다.
`queue_owner`는 현재 실행을 감싼 큐의 소유자를 나타낸다. `pipechain_lookup`이
true면 직접 실행 전에 설정된 기존 결과를 조회한다. 계획 조회는 외부 Pipechain 정책 파일을 읽거나
서버에 접속하지 않으며 설정의 유효성이나 결과의 존재·통과를 보장하지 않는다.
원격 작업 제출은 명시적인 `dva ci submit-pipechain`이 담당한다.

`dva ci reuse`는 명시한 Pipechain CLI로 기존 실행을 조회하고 별도로 지정한 영수증 검증기로 서명을 확인한다. 조회와 검증이 모두 성공한 뒤 동일한 실행이 여전히 최신인지 다시 조회한다. 로컬 검사를 실행하거나 원격 작업을 새로 제출하지 않는다.

```sh
dva ci reuse --project PROJECT_UUID --branch BRANCH --ref-type branch \
  --pipechain /absolute/path/pipechain --verifier /absolute/path/verification-receipt \
  --plan PLAN.json --public-key ISSUER_PUBLIC.pem --envelope RECEIPT.json
```

계획과 공개 키는 검증 정책을 관리하는 측이 제공한다. 도구 경로는 신뢰할 수 있는 절대 경로로 지정한다. 관리 체크아웃은 `--managed --repository-url URL --provider PROVIDER`도 필요하다. Pipechain 서버의 정확한 입력과 정책 digest, 성공 상태, 영수증의 발급자와 유효 기간이 모두 일치해야 성공한다. 찾지 못한 작업, 대기·실패, 오래된 결과, 조회 오류와 검증 오류는 성공으로 처리하지 않는다. 전체 시간 제한은 `--timeout`으로 지정하며 기본 30초, 최대 5분이다.

## 일반 CI 자동 조회

운영자가 신뢰 디렉터리의 JSON 파일 경로를 실행 환경의 `DVA_CI_PIPECHAIN_REUSE_FILE`로 전달하면 일반 `dva ci PROFILE`에서 먼저 원격 실행을 조회한다. 프로젝트 `.env`와 저장소 내부 설정 파일은 이 기능을 활성화하지 않는다. 자동 조회가 설정되지 않은 실행은 기존 경로를 따른다. `--fresh`, 미리보기, 큐 요청, 하위 프로젝트, Pipechain 내부 실행에는 적용하지 않는다.

JSON은 `Root`, `Remote`, `TargetRef`, `Profile`, `ProfileSHA256`, `Scope`, `Project`, `Branch`, `RefType`, `Managed`, `Repository`, `Provider`, `Pipechain`, `Verifier`, `Plan`, `PublicKey`, `Envelope` 필드를 쓴다. 모든 경로는 절대 경로다. 설정, 계획, 공개 키, 영수증과 실행 파일은 체크아웃 밖에 둔다. `Root`는 Git 최상위 디렉터리이고 `Remote`는 origin의 정확한 URL이며 `TargetRef`는 로컬 원격 추적 ref다. `Scope`는 서명 계획의 범위와 같아야 한다. `ProfileSHA256`은 같은 실행 설정에서 `dva ci reuse-profile-digest PROFILE`로 얻는다. 해석된 프로필이 바뀌면 운영자가 정책을 다시 대조해야 한다.

이 파일을 관리하는 운영자는 로컬 프로필과 원격 계획의 필수 검사, 도구 버전 및 실행 환경이 동등한지 확인한다. 해시는 프로필 정의의 변경을 감지하며 실행 환경의 동등성을 독립적으로 증명하지 않는다. 외부 Git 입력이 있는 프로필은 자동 재사용하지 않는다. 계획의 source, tree, target, base와 브랜치를 현재 깨끗한 체크아웃에 대조한다. 영수증 확인 후 Git 상태와 계획을 다시 확인한다. 원격에 동일 실행이 없으면 기존 로컬 경로로 실행한다. 대기·실패한 실행, 일치하지 않는 상태, 네트워크 또는 검증 오류는 오류를 반환하고 중복 실행을 시작하지 않는다.

`dva ci PROFILE --plan --json`의 `profile_sha256`도 같은 값을 제공한다. 단계 또는 OCI 환경값이 있으면 추측을 막기 위해 계획 출력에서 해시를 생략한다. 명시적인 `reuse-profile-digest` 명령은 환경값을 포함한 해시를 제공하므로 신뢰된 환경에서만 사용한다. 계획 출력은 검사를 실행하거나 환경 동등성을 보증하지 않는다.

## 명시적 원격 제출

`dva ci submit-pipechain PROFILE --policy /absolute/path/policy.json`은 위 외부 정책을 사용한다. 관리 체크아웃의 브랜치만 지원하며 Pipechain 작업 안에서는 호출할 수 없다. 제출 전에는 영수증 소유자와 빌드 ID를 미리 지정할 필요가 없다. 운영자는 먼저 원격 추적 ref를 최신화한다. 명령 자체는 fetch하지 않는다.

정확한 조회 결과가 `null`일 때만 계획·정책과 Git 상태를 다시 확인하고 키를 붙여 한 번 제출한다. CLI가 `--require-repository-url`과 `--require-provider`를 함께 전달하고 서버의 `submit-managed` 경로가 생성 전에 저장소 URL·공급자·정책 해시를 대조한다. 구버전에서 이 요청을 지원하지 않으면 제출을 중단한다. 제출 뒤 같은 저장소·공급자 조건으로 빌드 ID를 다시 조회한다. 응답이 유실되면 같은 입력으로 명령을 다시 호출한다. 입력 변경, 조회 오류, 응답 불일치가 발생해도 로컬 큐에 넣거나 다른 경로로 제출하지 않는다.

출력의 `action`은 기존 실행 발견(`existing`) 또는 제출 후 확인(`submitted`)을 뜻한다. 종료 코드 0은 빌드 ID 확인까지만 의미한다. 실패한 실행도 자동으로 재시작하지 않는다. 검사 판정에는 실제 실행 소유자가 반영된 계획과 서명 영수증으로 `dva ci reuse`를 사용한다.
