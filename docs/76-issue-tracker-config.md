# 이슈 트래커 연동: 설정과 dedupe

상태: **채택(2026-12-07)**. 설정·검증·`preview`·`check`와 `command` 어댑터를 구현했고, 트래커에 쓰는 명령(`--report`)은 미구현이다. 전체 설계는 [이슈 트래커 연동 설계](76-issue-tracker-design.md),
어댑터 계약은 [어댑터와 command 프로토콜](76-issue-tracker-adapters.md)이 소유한다.

## 선언

```yaml
tracker:
  project_key: payments-api        # 필수. fingerprint 네임스페이스
  provider: gitlab                 # github | gitlab | jira | command
  gitlab:
    base_url: https://gitlab.example.com
    project: platform/payments-api
    token_env: DVA_TRACKER_TOKEN   # 변수 이름. 값은 환경에서만 읽는다
    ca_file: certs/corp-ca.pem     # 선택. 시스템 신뢰 저장소에 더한다
  secret_env: [SAMPLE_PIN]         # 선택. 값을 더 가릴 변수 이름
  labels: [dva]                    # 모든 이슈에 붙인다
  dedupe:
    on_open: comment               # comment(기본) | silent
    on_closed: new                 # new(기본) | reopen
  limits:
    max_items_per_run: 5           # 기본 5
  events:
    ci_failure:
      enabled: true
      profiles: [full]             # 필수. 보고할 수 있는 프로필
      labels: [ci-failure]
      include_message: false       # 메시지 발췌(기본 끔)
      log_excerpt: { max_lines: 0 }
    validate: { enabled: false, include_warnings: false, include_message: false }
    doctor:   { enabled: false, include_message: false }
```

- 이벤트는 기본 `enabled: false`다. 비활성 이벤트의 `--report`는 트래커에 접속하지 않는다.
  블록이 없으면 `dva tracker check`·`status`는 "tracker not configured"로 0이 아닌 코드를 낸다.
  `check`·`status`는 사용자가 명시적으로 호출한 읽기이므로 이벤트 활성화와 무관하게 동작한다.
- provider 설정은 `provider`와 같은 이름의 하위 블록 하나만 허용한다. 다른 provider 블록이
  있으면 검증 오류다(선택되지 않은 설정이 조용히 무시되지 않게).
- 같은 설정 root에는 provider가 하나다. fingerprint 네임스페이스를 둘로 나누지 않기 위해서다.

### provider 블록

| provider | 필수 | 선택(기본값) |
|---|---|---|
| `github` | `repository`(`owner/name`), `token_env` | `base_url`(`https://api.github.com`), `ca_file`, `insecure_http`(false), `timeout`(15s) |
| `gitlab` | `base_url`, `project`(경로 또는 id), `token_env` | `ca_file`, `insecure_http`(false), `timeout`(15s) |
| `jira` | `base_url`, `deployment`(`cloud`·`data_center`), `project`(키), `issue_type`, `token_env`; `cloud`면 `email_env` | `reopen_transition`, `ca_file`, `insecure_http`(false), `timeout`(15s) |
| `command` | `check`, `find`, `create` argv | `comment`·`reopen`·`status` argv, `env`·`secret_env`(변수 이름), `timeout`(15s) |

- Jira Cloud·Data Center는 URL로 추측하지 않고 `deployment`로 고른다. `email_env`는 `cloud`
  전용 필수 값이다. `reopen_transition`은 워크플로 전이 이름이며 추측하지 않는다.
- `timeout`은 작업 하나의 deadline(1s~60s)이다. `env`·`secret_env`는 모두 자식에 전달하고
  `secret_env` 값만 redaction한다.

## 병합과 소유

- modules와 `dva.override.yml`은 다른 map 섹션처럼 key별 deep merge를 따른다
  ([병합 규칙](30-config-merge-semantics.md)). `provider`는 구조적 필드라서 override에서 바꾸면
  `plugin`·`runner`처럼 hard error다.
- 보고는 결과를 소유한 설정의 `tracker`를 쓴다. `dva ci --project api`는 child의 블록,
  `--subproject api`는 root의 블록을 쓰고 fingerprint에 subproject 이름을 넣는다.
  child가 블록을 선언하지 않으면 parent 값을 상속하지 않는다(실행 소유권, TASK-264).

## 검증 규칙

`dva validate`가 실행 전에 거부하는 경우다.

- `project_key`가 없거나 `^[a-z0-9][a-z0-9._-]{0,63}$`가 아니다.
- `provider`가 알 수 없는 값이다. 선택한 provider의 필수 필드가 없거나 표에 없는 필드가 있다.
  Jira `deployment`가 두 값 밖이거나 `email_env`가 `deployment`와 맞지 않는다. `timeout`이
  1s~60s 밖이다.
- `enabled`·`include_message`·`include_warnings`·`insecure_http`가 YAML bool이 아니다(`"true"` 같은
  문자열도 거부). 생략하면 모두 false다. `tracker` 블록 어느 깊이든 이 문서에 없는 키가 있다. 두 규칙은
  modules와 `dva.override.yml`의 블록에도 적용하며, 거부한 bool은 false로 다룬다.
- `token_env`·`email_env`·`secret_env`·`command.env`·`command.secret_env` 항목이 환경 변수 이름 형식
  (`^[A-Za-z_][A-Za-z0-9_]*$`)이 아니다.
  토큰 값을 받을 필드는 스키마에 없으므로 `token:` 같은 키는 알 수 없는 필드로 거부된다.
- GitHub `repository`가 `owner/name`이, Jira `project`가 `^[A-Za-z][A-Za-z0-9_]*$`가 아니다.
  `issue_type`·`reopen_transition`이 한 줄이 아니다. argv의 첫 요소가 비었다. `null`은 생략과 같다.
- `base_url`이 `https`가 아니고 loopback(`localhost`·`127.0.0.0/8`·`::1`)도 아닌데 `insecure_http: true`가
  없다. `base_url`에 userinfo·query·fragment가 있다.
- `events.ci_failure.enabled: true`인데 `profiles`가 비었거나 선언되지 않은 프로필을 가리킨다.
- `log_excerpt.max_lines`가 0~200 밖이다. `max_items_per_run`이 1~50 밖이다.
- `dedupe.on_closed: reopen`인데 command provider에 `reopen` 작업이 없거나 Jira에
  `reopen_transition`이 없다.
- `dedupe.on_open: comment` 또는 `on_closed: reopen`(재오픈 뒤 댓글)인데 command provider에
  `comment` 작업이 없다.
- label이 DVA 공통 규칙을 어긴다: 1~50자, `^[A-Za-z0-9][A-Za-z0-9._:-]*$`. provider별 제한을
  따로 두지 않고 쉼표·공백 구분자 문제가 없는 보수적 규칙 하나로 막는다. provider가 그래도
  거부하면 전송 시 `invalid` 오류로 드러난다. fingerprint label `dva-fp-v1-<24hex>`(34자)도
  이 규칙 안에 있다.

검증 오류는 필드 이름만 적고 거부한 값을 되풀이하지 않는다(`token_env`에 토큰을 붙여 넣은 경우).
검증은 네트워크와 환경 변수 값을 읽지 않는다. 변수 존재와 인증은 `dva tracker check`가 확인한다.

## fingerprint

```text
fingerprint = "v1-" + hex(sha256(join("\x00", "v1", project_key, source, scope, subject, signature)))[:24]
```

| source | scope | subject | signature |
|---|---|---|---|
| `ci` | `<profile>` 또는 `<profile>@<subproject>` | 단계 이름, 프로필 deadline이면 `(profile)` | 단계 `status` + 정규화한 `error` |
| `validate` | `-` | 경고·오류 `category` (스키마 오류는 [`schema:<path>`](76-issue-tracker-fields.md#스키마-경로)) | 정규화한 첫 줄 메시지 |
| `doctor` | `-` | 검사 `name` | 정규화한 `finding` |

signature는 [텍스트 처리 계약](76-issue-tracker-redaction.md)(비밀값 가림, 경로 치환)을 지킨
뒤 **정규화**한 값이다: 7자 이상 16진수 → `<hex>`, 10진수 → `<n>`, 연속 공백 → 하나, 앞뒤 공백
제거, 512바이트. 정규화는 signature에만 쓰며, signature 원문은 보내지 않고 해시 입력으로만
쓴다. 로그 본문은 signature에 넣지 않는다. 같은 원인이라도 출력 순서·시간이 매번 달라
fingerprint가 흔들리기 때문이다. 로그 발췌는 본문에만 들어가며 정규화하지 않는다(줄 번호 보존).

96비트(24 hex)는 label 길이 제한 안에 들어가면서 한 프로젝트의 문제 수에서 충돌을 무시할 수 있다.
`v1`은 규칙 버전이다. 정규화를 바꾸면 `v2`로 올리고 이전 이슈와 자동으로 합치지 않는다.

## marker와 조회

- 본문 마지막 줄에 보이는 marker `dva-fingerprint: v1-<24hex>`를 쓴다. HTML 주석은 Jira 등에서
  렌더링·검색 방식이 달라 쓰지 않는다.
- label을 지원하는 provider는 `dva-fp-v1-<24hex>` label을 더하고 그 정확 일치로 찾는다.
- DVA는 조회 결과마다 본문(또는 command 응답의 `fingerprint`)의 marker를 다시 확인한다.
- 로컬 dedupe 상태는 없다. 트래커가 유일한 정본이다.

## dedupe 정책

| 조회 결과 | `on_open: comment` | `on_open: silent` |
|---|---|---|
| 열린 이슈 1개 | 댓글(발생 시각, run ID, commit) → `commented` | `unchanged` |
| 열린 이슈 여러 개 | 가장 오래된 이슈에 댓글, 나머지 id를 경고로 보고 | `unchanged`, 같은 경고 |
| 닫힌 이슈만 | `on_closed: new`면 새 이슈(본문에 이전 이슈 링크), `reopen`이면 다시 열고 댓글 | 같음 |
| 없음 | 새 이슈 → `created` | 같음 |

조회는 닫힌 항목을 포함한 모든 상태를 돌려줘야 한다
([어댑터 계약](76-issue-tracker-adapters.md#어댑터-계약)). "가장 오래된" 순서는 `created_at`
오름차순(없는 항목은 뒤)이고, 같으면 `id`를 비교한다(둘 다 10진수면 수 크기, 아니면 바이트
순). 머신마다 같은 이슈를 고르게 하려는 결정적 순서다.

두 머신이 동시에 처음 실패를 보내면 중복 생성이 가능하다. 생성 뒤 한 번 더 조회해 열린 이슈가
여럿이면 경고로 보고한다. DVA는 중복 이슈를 닫지 않는다. 생성을 원자적으로 막는 provider
(예: 멱등 키를 받는 CLI)는 command 프로토콜의 `idempotency_key`로 이를 막을 수 있다.

## 본문

제목: `[dva] <project_key> <source> <scope> <subject>: <status>`(120자). 제목·본문·댓글은
[허용 필드](76-issue-tracker-redaction.md#허용-필드)와 opt-in [발췌](76-issue-tracker-redaction.md#발췌)로만
만들고, 본문 마지막 줄은 marker다.
