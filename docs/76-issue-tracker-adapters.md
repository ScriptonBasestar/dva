# 이슈 트래커 연동: 어댑터와 command 프로토콜

상태: **채택(2026-12-07), 미구현**. 전체 설계는 [이슈 트래커 연동 설계](76-issue-tracker-design.md),
설정·fingerprint는 [설정과 dedupe](76-issue-tracker-config.md)가 소유한다.

## 어댑터 계약

dedupe 엔진(조회 → 생성·댓글·재오픈 결정)은 공통 코드 하나이며 어댑터는 아래 작업만 구현한다.

| 작업 | 입력 | 출력 | 필수 |
|---|---|---|---|
| `check` | 없음 | 인증 주체 이름(선택) | 예 |
| `find` | fingerprint, label | 항목 0개 이상 | 예 |
| `create` | 제목, 본문, labels, fingerprint, 멱등 키 | 항목 1개 | 예 |
| `comment` | id, 본문 | 항목 1개 | `on_open: comment`일 때 |
| `reopen` | id | 항목 1개 | `on_closed: reopen`일 때 |
| `status` | id | 항목 1개 | 상태 읽기에 |

항목은 `id`, `url`, `state`, `fingerprint`, `updated_at`(RFC 3339, 선택)이다. `state`는
`open`·`closed` 두 값으로 정규화한다. 트래커 고유 상태(예: Jira "In Progress")는 어댑터가
매핑하며, 매핑할 수 없으면 `protocol` 오류다. 추측해서 open으로 두지 않는다.

**오류 종류**: `auth`(401·403, 토큰 변수 없음), `not_found`, `rate_limited`, `unavailable`
(timeout·연결·5xx), `protocol`(응답 형식 위반), `invalid`(트래커가 요청을 거부). 엔진은 종류와
redaction한 메시지를 결과에 남긴다.

**timeout과 재시도**: 작업마다 context deadline(기본 15초, `timeout`으로 1~60초)을 둔다. `find`·
`status`·`check`만 `unavailable`·`rate_limited`에 한 번 재시도한다. `create`·`comment`는 멱등이
아니므로 재시도하지 않고, 결과가 불명확하면 `find`로 다시 확인해 보고한다.

**멱등성**: 엔진은 `create` 전에 항상 `find`한다. 요청에는 fingerprint와 같은 `idempotency_key`를
넣는다. 이를 지원하는 provider는 중복 생성을 막고, 지원하지 않는 provider는 무시한다.

## 내장 어댑터 선택

| 후보 | 인터페이스 | 인증 | 폐쇄망·기업 사용 | 결정 |
|---|---|---|---|---|
| GitLab Issues | 공개 REST v4 | `PRIVATE-TOKEN`·project access token | self-managed CE(MIT)·EE, 사내 SSO 뒤 PAT | 1차(c) |
| GitHub Issues | 공개 REST v3 | fine-grained PAT·App 토큰 | GitHub Enterprise Server `base_url` | 1차(c) |
| Jira | REST v2(Data Center)·v3(Cloud) | DC PAT(Bearer), Cloud 이메일+API 토큰 | Data Center 자체 호스팅 | 2차(g) |
| CE task board | `ce task new issue` CLI | 로컬 파일 | 로컬 | command 예시(h) |
| bd (beads) | CLI | 로컬 | 로컬 | command 예시(h) |
| task_manager | CLI | 도구 소유 | 도구 소유 | command 예시(h) |

기준: (1) 공개·버전 고정된 표준 인터페이스, (2) 환경 변수 토큰만으로 인증, (3) self-hosted
배포가 있어 SaaS 없이 폐쇄망에서 동작, (4) 라이선스와 SSO 환경에서 발급 가능한 토큰,
(5) 정확 일치 label 조회. GitLab·GitHub은 다섯 가지를 모두 만족하고 요청 모양이 같아 함께
낸다. Jira는 Cloud·DC의 API 버전과 본문 형식(ADF·wiki)이 달라 별도 단계로 둔다.
CLI 도구는 DVA 바이너리가 그 도구에 의존하지 않도록 코드가 아닌 command 설정 예시로만 낸다.
OAuth 브라우저 흐름과 SSO 직접 연동은 하지 않는다. SSO 조직은 그 조직이 발급한 토큰을 쓴다.

내장 어댑터는 HTTP 클라이언트에 시스템 신뢰 저장소와 `ca_file`, 표준 `HTTPS_PROXY`·`NO_PROXY`를
쓴다. 토큰은 `Authorization` 헤더에만 넣고 URL·로그에 쓰지 않는다.

## command 어댑터

```yaml
tracker:
  provider: command
  command:
    env: [TM_TOKEN]          # 자식에 전달할 변수 이름. PATH·HOME·LANG 외에는 이것만 전달
    timeout: 20s
    check:   [tm, whoami]
    find:    [tm, issue, search, --label, "{label}", --json]
    create:  [tm, issue, create, --json]
    comment: [tm, issue, comment, "{id}", --json]
    reopen:  [tm, issue, reopen, "{id}", --json]
    status:  [tm, issue, show, "{id}", --json]
```

- 각 작업은 argv 배열이다. 셸을 거치지 않는다. 작업 디렉터리는 설정 root다.
- 치환자는 `{fingerprint}`, `{label}`(`dva-fp-…`), `{id}`, `{project_key}`뿐이다. 알 수 없는
  치환자는 검증 오류다. 제목·본문은 argv에 넣지 않고 stdin JSON으로만 전달한다(프로세스 목록
  노출과 따옴표 문제를 피한다).
- 자식 환경은 `PATH`, `HOME`, `LANG`과 `env`에 적은 변수만 받는다. DVA 실행의 전체 환경과
  해석된 env 입력을 넘기지 않는다.

### stdin 요청

```json
{"protocol": "dva.tracker/v1", "operation": "create", "project_key": "payments-api",
 "fingerprint": "v1-0123456789abcdef01234567", "label": "dva-fp-v1-0123456789abcdef01234567",
 "idempotency_key": "v1-0123456789abcdef01234567", "id": null,
 "labels": ["dva", "ci-failure", "dva-fp-v1-0123456789abcdef01234567"],
 "title": "...", "body": "..."}
```

`find`·`status`·`check`에도 같은 문서를 보내며 쓰지 않는 필드는 `null`이다.

### stdout 응답

```json
{"protocol": "dva.tracker/v1",
 "items": [{"id": "42", "url": "https://tm.example/42", "state": "open",
            "fingerprint": "v1-0123456789abcdef01234567", "updated_at": "2026-12-07T10:00:00Z"}]}
```

- 종료 0과 stdout의 JSON 객체 하나(최대 1 MiB)가 성공이다. `find`는 0개 이상, 다른 작업은
  정확히 1개 항목을 돌려준다. `fingerprint`가 요청과 다른 항목은 버린다.
- 실패는 0이 아닌 종료다. stdout에 `{"protocol": "dva.tracker/v1", "error": {"kind": "auth",
  "message": "..."}}`가 있으면 그 종류를 쓰고, 없으면 `unavailable`로 분류한다. stderr는
  redaction 후 마지막 4 KiB만 오류 메시지에 남긴다.
- `protocol` 값이 다르거나 JSON이 아니면 `protocol` 오류다. timeout이면 프로세스 그룹을 종료하고
  `unavailable`로 기록한다.
