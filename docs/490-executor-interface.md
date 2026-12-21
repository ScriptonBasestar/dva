# 선택형 CI 실행기 등록과 결과 조회

`dva-ci-executor`는 한 번 호출할 때 UTF-8 JSON 문서 하나를 읽고 응답 하나를 쓴다.
독립 CLI와 [기존 큐](ci-queue-requests.md)는 그대로 사용할 수 있다.
큐 제출은 계획과 소유자 승인이 필요한 변경 작업이다. 실행기는 검사 단계를 시작하지 않는다. 큐 입장과 실행은 [drain](ci-queue-drain.md)이 맡는다.

## 설치와 등록

- 기본 빌드와 별도인 `make build-ci-executor`로 빌드한다. `make install-ci-executor`는
  기존 설치기의 `LOCAL_BIN_DIR`, `GO_BIN_DIR`를 사용한다. 설치만으로 호출 권한이나 대상이 생기지 않는다.
- 큐 소유자가 관리하는 디렉터리에 실행 파일과 같은 이름 뒤에 `.json`을 붙인
  일반 파일을 둔다. 현재 사용자 소유, 권한 0600, 심볼릭 링크 금지다.
  예시는 `{"target":"build","root":"/srv/project","profile":"full"}`이다.
  한 파일이 하나의 대상과 프로필을 허용한다. root는 신뢰하는 설정 디렉터리의 실제 절대 경로다.
  작업 트리, 로컬 설정, Git과 프로필의 실행 내용을 신뢰할 수 있을 때만 등록한다.
- 실행 파일은 인자 없이 호출한다. 환경은 계정 홈과 고정 도구 경로로 제한한다.
  큐가 지원되는 Unix와 `git cat-file -Z`를 지원하는 Git이 필요하다.
  `version` 인자는 설치된 빌드의 커밋을 확인할 때만 쓴다.
- 등록 전에 `dva-ci-executor capabilities`로 실행기 프로세스의 OS·아키텍처와
  논리 CPU 수, 고정 경로의 git·docker·podman·colima 명령 유무를 JSON으로 읽는다.
  이 명령은 설정 파일과 큐를 읽거나 엔진에 연결하지 않는다. 명령이 있어도 소켓 권한,
  게스트 아키텍처와 처리 여유는 별도로 확인한다. 대상 등록과 승인 절차는 그대로다.
- 등록자는 아래 요청에 대한 표준 출력 전체와 실행 파일 각각의 SHA-256, 응답의 revision,
  허용 대상과 작업을 고정한다. 설정 변경 시 다시 등록한다. 등록과 파일 교체는 설치자만 맡는다.
  일반 요청에는 경로·명령·환경 변수·자격증명을 넣지 않는다.

```json
{"contract_version":"1.0.0","kind":"request","executor_id":"dva-ci","method":"describe"}
```

## executor-v1 호출

비동기 변경 작업 `ci.queue`만 제공한다. 각 문서의 상한은 64 KiB다.
중복 키, 잘못된 형식, 추가 필드나 문서는 거부한다. 아래는 시작 요청의 형태다.

```json
{
  "contract_version":"1.0.0","kind":"request","executor_id":"dva-ci",
  "method":"start","operation":"ci.queue","target":"build",
  "execution_id":"build-1","attempt_id":"try-1","idempotency_key":"ci-1",
  "correlation_id":"trace-1","fence":1,
  "plan_ref":"plan-EXAMPLE","plan_digest":"REPLACE_WITH_PLAN_SHA256","approval_ref":"decision-1",
  "input":{"head":"0123456789abcdef0123456789abcdef01234567"}
}
```

- `validate`와 `plan`은 위 예에서 method를 바꾸고 실행·시도·키·상관 ID, fence와
  세 참조 필드(`plan_ref`, `plan_digest`, `approval_ref`)를 뺀다.
  현재 체크아웃의 전체 소문자 커밋 ID, 추적 파일의 일치, 프로필의 입장 조건과
  선택 입력 `base`(비교 커밋), `rerun_of`(실패한 요청 ID)를 확인한다.
- `plan`은 큐에 제출하지 않고 대상 범위와 계획 참조·지문·만료 시각을 반환한다.
  동일한 설치 설정과 큐 요청(커밋·비교 기준·환경 입력 포함), 재실행 원본에는 15분 동안
  같은 계획을 돌려준다. 만료 후 새 계획을 받으면 기존 승인을 재사용할 수 없다.
- `start`는 다시 검증하고 필수 요청으로 접수한다. `progress.handle`은 DVA 요청 ID다.
  이미 종료한 요청도 접수 응답 후 결과를 읽는다. 접수만으로 성공을 판단하지 않는다.
- `inspect`와 `result`는 원래 식별자와 fence를 그대로 두고 input 대신 handle을 보낸다.
  `recover`는 둘 다 생략하고 원래 시도의 handle만 찾는다. 조회 중 새 접수는 없다.
  대기와 실행은 각각 accepted와 running이다. 최종 출력은 request_id, head, state다.
  증거 참조 `dva:request:<ID>`로 큐 기록과 원본 영수증을 조회한다.
  소유자와 요청·커밋·시도가 일치하는 원본 영수증을 검증한다. 표준 계약은 전체 범위와 충족 여부도 확인한다.
  검증된 pass만 succeeded/complete다. 실패·건너뜀과 취소는 접수 효과만
  확인한 partial이다. 미확정 상태는 unknown 오류다. 실행기의 취소 기능은 없다.
- 명시적 재실행은 같은 큐 키의 가장 최근 실패를 `rerun_of`에 지정하고 새 키와 시도 ID를
  사용한다. 큐의 재실행 한도를 그대로 적용한다. 기존 키를 재전송하면 원래 ID가 유지된다.

## 소유자 승인

등록 시 `describe`의 새 지문과 실행 파일 지문을 다시 고정한다. 기존 등록에 승인을
자동으로 부여하지 않는다. 운영자는 `plan`의 대상, 설치 설정, 커밋과 입력을 검토하고
아래 한 건의 결정을 바인딩 옆 `dva-ci-executor.json.approval`에 원자적으로 게시한다.
예시 값은 실제 계획과 계정에 맞춰 교체한다.

```json
{
  "principal":"uid:501","key":"ci-1","fence":1,
  "approval_ref":"decision-1","plan_ref":"plan-EXAMPLE",
  "plan_digest":"REPLACE_WITH_PLAN_SHA256","expires_at":"2030-01-01T00:00:00Z"
}
```

실행 계정이 소유한 0600 일반 파일만 허용한다. `principal`은 그 계정의 숫자 UID에
`uid:`를 붙인다. 같은 계정에서 승인 파일을 바꿀 수 있는 프로세스는 신뢰 경계 안에 있다.
파일 경로와 승인 주체를 호출자가 전달할 수 없다. 기한은 계획 만료 이하여야 한다.
호출 측에도 같은 키·세대·계획·승인과 기한을 등록한다. 실행기는 큐 잠금 안에서 반영 직전
현재 입력과 바인딩, 계획과 결정을 대조한다. 승인 파일을 지우거나 교체하면 이전 결정으로
새 요청을 접수할 수 없다. 이미 접수한 시도의 조회와 복구에는 승인 파일이 필요 없다.
동일한 시작 요청을 재전송하면 원래 요청만 돌려주며 참조가 바뀐 재전송은 거부한다.

## 중단과 보존

대상별 요청 키와 시도, 입력 지문을 큐 잠금 아래 요청 파일보다 먼저 기록한다.
같은 저장소·설정 디렉터리·프로필에서 이전 세대의 새 요청은 거부한다.
요청 ID를 이미 기록한 뒤 쓰기가 끊겼거나 보존 기한이 지나 큐 기록을 찾지 못하면
자동 재실행을 막는다. 호스트 요청 디렉터리의 `executor-*` 기록은 큐 정리 후에도
남는다. 실행 이력을 확인할 때까지 삭제하거나 다른 대상으로 재사용하지 않는다.
전송 실패와 비정상 종료는 효과를 확정하지 않는다. 원본과 대조할 수 없으면 운영자가 확인한다.
