# 이슈 트래커 연동: 어댑터와 command 프로토콜

상태: **채택(2026-12-07)**. `check`·`command`만 구현했다. 전체 설계는 [이슈 트래커 연동 설계](76-issue-tracker-design.md),
설정·fingerprint는 [설정과 dedupe](76-issue-tracker-config.md)가 소유한다.

## 어댑터 계약

dedupe 엔진(조회 → 생성·댓글·재오픈 결정)은 공통 코드 하나이며 어댑터는 아래 작업만 구현한다.

| 작업 | 작업별 입력(식별 필드 외) | 출력 | 필수 |
|---|---|---|---|
| `check` | 없음 | `principal`(선택), `find_states: all`, `find_consistency` | 예 |
| `find` | 없음 | 모든 상태(닫힘·보관 포함)의 항목 0개 이상 | 예 |
| `create` | 제목, 본문, labels, 멱등 키 | 항목 1개 | 예 |
| `comment` | id, 본문 | 항목 1개 | `on_open: comment` 또는 `on_closed: reopen`일 때 |
| `reopen` | id | 항목 1개 | `on_closed: reopen`일 때 |
| `status` | id | 항목 1개 | 상태 읽기에 |

항목은 `id`, `url`, `state`, `fingerprint`, `created_at`·`updated_at`(RFC 3339, 선택)이다.
`state`는 `open`·`closed` 두 값으로 정규화한다. 트래커 고유 상태(예: Jira "In Progress")는
어댑터가 매핑하며, 매핑할 수 없으면 `protocol` 오류다. 추측해서 open으로 두지 않는다. 보관·삭제
표시된 항목은 `closed`다.

**조회 완전성**: `find`는 fingerprint가 같은 항목을 상태와 무관하게, 모든 페이지를 읽어 돌려줘야 한다. 열린
항목만 보는 조회는 닫힌 이슈 행과 멱등 키를 깨뜨린다. 어댑터는 `check`에서 `find_states: all`을
선언해야 하며, 없으면 `check`가 `protocol` 오류로 실패한다. `find_consistency`는 `immediate`
(방금 만든 항목이 바로 보임) 또는 `lagged`(색인 지연)다. `lagged`면 엔진은 생성 확인을 `find`
대신 `status(id)`로 하며, `status` 작업이 없는 `lagged` 어댑터는 `check`가 실패한다.

**오류 종류**: `auth`(401·403, 토큰 변수 없음), `not_found`, `rate_limited`, `unavailable`
(timeout·연결·5xx), `protocol`(응답 형식 위반), `invalid`(트래커가 요청을 거부). 엔진은 종류와
redaction한 메시지를 결과에 남긴다.

**timeout과 재시도**: 작업마다 context deadline(기본 15초, `timeout`으로 1~60초)을 둔다. `find`·
`status`·`check`만 `unavailable`·`rate_limited`에 한 번 재시도한다. `create`·`comment`는 멱등이
아니므로 재시도하지 않고, 결과가 불명확하면 `find`로 다시 확인해 보고한다.

**멱등성**: 엔진은 `create` 전에 항상 `find`한다. `idempotency_key`는 fingerprint가 아니라
"이 조회 결과에서 한 번의 생성 시도"를 식별한다.

```text
idempotency_key = fingerprint + ":" + h
h = "0"                                      (find 결과 없음)
h = hex(sha256(join("\n", sort(닫힌 항목 id))))[:12]   (닫힌 항목만 있음)
```

같은 시점에 같은 결과를 본 두 머신은 같은 키를 내므로 키를 받는 provider가 하나만 만든다.
이전 항목이 닫힌 뒤 재발하면 닫힌 id 집합이 키에 들어가 키가 바뀐다. 그래서 키 일치로 기존
항목을 돌려주는 도구(예: 보관함까지 찾는 CLI)도 닫힌 항목에 재발을 묶지 않는다. 문자는
`[A-Za-z0-9:-]`, 최대 40자다. 키를 지원하지 않는 provider는 무시한다.

`create` 응답 항목에 `"existing": true`가 있으면 엔진은 그 항목을 `state`에 따라 dedupe 표로
다시 보낸다. `open`이면 `on_open` 정책을 적용한다(동시 생성 경쟁에서 진 경우). `closed`면
`find`가 그 항목을 빠뜨린 것이므로 "find omitted closed item <id>" 경고를 남기고, 그 id를 닫힌
항목 집합에 더해 키를 다시 계산한 뒤 `on_closed` 정책을 한 번만 적용한다. 두 번째 응답도
`existing`이면 `protocol` 오류로 멈춘다.

**생성 확인**: label을 쓰는 provider는 `create` 응답 항목에 fingerprint label이 붙었는지
확인한다. 없으면 이슈 URL과 함께 `invalid`("fingerprint label not applied")로 보고한다(GitHub은
push 권한이 없는 토큰의 label을 조용히 버린다). 생성 확인(`immediate`면 재조회, `lagged`면
`status(id)`)에서 방금 만든 항목이 안 보여도 같은 오류다. 그대로 두면 다음 실패가 중복을 만든다.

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
(5) 정확 일치 label 조회. GitLab·GitHub은 모두 만족하고 요청 모양이 같아 함께 낸다. Jira는
Cloud·DC의 API 버전과 본문 형식(ADF·wiki)이 달라 따로 낸다. CLI 도구는 command 예시로만 낸다.

| provider | `find` | consistency | `check` 확인 | 상태 매핑 |
|---|---|---|---|---|
| GitHub | `GET /repos/{o}/{r}/issues?state=all&labels=<fp>` (`pull_request` 항목 제외) | immediate | 인증 주체와 저장소 `permissions.push`(label 부착 권한) | `open`·`closed` |
| GitLab | `GET /projects/:id/issues?labels=<fp>` (`state` 생략 = 전체) | immediate | 인증 주체와 프로젝트 접근 수준 Planner(15) 이상 | `opened`→open, `closed`→closed |
| Jira Cloud | `POST /rest/api/3/search/jql` (`project = "<key>" AND labels = "<fp>"`); 생성 확인은 `reconcileIssues`에 새 id | immediate | 아래 Jira 권한 | status category `done`→closed, 그 밖→open |
| Jira DC | `GET /rest/api/2/search` (같은 JQL) | lagged | 같음 | 같음 |

검색 API(GitHub `search/issues` 등)는 색인이 늦어 방금 만든 이슈를 놓치므로 쓰지 않는다.
GitHub `check`는 `permissions.push: false`면 `auth`로 실패하고, 응답에 `permissions`가 없으면
(App 설치 토큰에서 보장을 확인하지 못함) 경고만 낸다. 권위 있는 방어는 생성 확인의 label 검사다.
GitLab에서 새 이슈에 label을 붙이려면 Planner 이상이 필요하다(Planner가 없는 버전은 Reporter).
Jira Cloud의 `search/jql`은 `reconcileIssues`로 지정한 이슈에 read-after-write를 보장하므로
생성 확인에 새 id를 넣는다. Data Center는 그런 옵션이 없어 `lagged`로 선언하고 `GET issue`로
확인하며, 동시 생성 경고는 다음 실행의 조회로 미룬다.

**Jira 권한**(`GET mypermissions`로 확인): 항상 `BROWSE_PROJECTS`·`CREATE_ISSUES`,
`on_open: comment` 또는 `on_closed: reopen`이면 `ADD_COMMENTS`, `on_closed: reopen`이면
`TRANSITION_ISSUES`. 재오픈은 `reopen_transition`(전이 이름)을 쓰며 없으면 검증 오류다.

## command 어댑터

```yaml
tracker:
  provider: command
  command:
    env: [TM_PROJECT]        # 자식에 전달할 변수 이름(비밀 아님)
    secret_env: [TM_TOKEN]   # 자식에 전달하고 값을 redaction한다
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
  치환자는 검증 오류다. 제목·본문은 stdin JSON으로만 전달한다.
- 자식 환경은 `PATH`, `HOME`, `LANG`과 `env`·`secret_env`에 적은 변수만 받는다. DVA 실행의 전체 환경과
  해석된 env 입력을 넘기지 않는다.

### stdin 요청

```json
{"protocol": "dva.tracker/v1", "operation": "create", "project_key": "payments-api",
 "fingerprint": "v1-0123456789abcdef01234567", "label": "dva-fp-v1-0123456789abcdef01234567",
 "idempotency_key": "v1-0123456789abcdef01234567:0", "id": null,
 "labels": ["dva", "ci-failure", "dva-fp-v1-0123456789abcdef01234567"],
 "title": "...", "body": "..."}
```

모든 작업이 이 문서를 받는다. 식별 필드 `project_key`·`fingerprint`·`label`은 항상 채우고,
그 작업이 쓰지 않는 필드는 `null`이다. 값은 [허용 필드](76-issue-tracker-redaction.md#허용-필드)와
발췌뿐이다.

### stdout 응답

```json
{"protocol": "dva.tracker/v1",
 "items": [{"id": "42", "url": "https://tm.example/42", "state": "open",
            "fingerprint": "v1-0123456789abcdef01234567", "updated_at": "2026-12-07T10:00:00Z"}]}
```

- 종료 0과 stdout의 JSON 객체 하나(최대 1 MiB)가 성공이다. `find`는 0개 이상, `comment`·
  `reopen`·`status`·`create`는 정확히 1개를 돌려준다. `check`는 `items` 대신
  `"check": {"principal": "...", "find_states": "all", "find_consistency": "immediate"}`를
  돌려준다. `fingerprint`가 요청과 다른 항목은 버린다. `create` 항목은
  `existing`(bool)을 가질 수 있다.
- 실패는 0이 아닌 종료다. stdout에 `{"protocol": "dva.tracker/v1", "error": {"kind": "auth",
  "message": "..."}}`가 있으면 그 종류를 쓰고, 없으면 `unavailable`로 분류한다. stderr는
  redaction 후 마지막 4 KiB만 오류 메시지에 남긴다.
- `protocol` 값이 다르거나 JSON이 아니면 `protocol` 오류다. timeout이면 프로세스 그룹을 종료하고
  `unavailable`로 기록한다.
- 나머지는 [세부 규칙](76-issue-tracker-fields.md#command-세부-규칙).
